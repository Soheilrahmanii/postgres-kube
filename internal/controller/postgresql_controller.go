/*
Copyright 2026 Soheil Rahmani.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package controller

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"

	dbv1alpha1 "github.com/soheil/postgres-operator/api/v1alpha1"
	"github.com/soheil/postgres-operator/internal/controller/builders"
	pgmetrics "github.com/soheil/postgres-operator/internal/metrics"
)

const (
	finalizerName  = "db.soheil.io/finalizer"
	requeueAfter   = 30 * time.Second
	passwordLength = 32
)

// PostgreSQLReconciler reconciles PostgreSQL objects.
type PostgreSQLReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// RBAC markers — controller-gen generates ClusterRole from these.
// +kubebuilder:rbac:groups=db.soheil.io,resources=postgresqls,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=db.soheil.io,resources=postgresqls/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=db.soheil.io,resources=postgresqls/finalizers,verbs=update
// +kubebuilder:rbac:groups=apps,resources=statefulsets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=services,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=secrets,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,resources=persistentvolumeclaims,verbs=get;list;watch;delete
// +kubebuilder:rbac:groups=batch,resources=cronjobs,verbs=get;list;watch;create;update;patch;delete

func (r *PostgreSQLReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := log.FromContext(ctx)
	start := time.Now()

	pg := &dbv1alpha1.PostgreSQL{}
	if err := r.Get(ctx, req.NamespacedName, pg); err != nil {
		if apierrors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	// Instrument every exit path.
	defer func() {
		pgmetrics.ReconcileDuration.WithLabelValues(pg.Namespace, pg.Name).
			Observe(time.Since(start).Seconds())
	}()

	// Handle deletion via finalizer before any reconciliation.
	if !pg.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, r.reconcileDelete(ctx, pg)
	}

	// Ensure finalizer is present so we can clean up on deletion.
	if !controllerutil.ContainsFinalizer(pg, finalizerName) {
		controllerutil.AddFinalizer(pg, finalizerName)
		if err := r.Update(ctx, pg); err != nil {
			return ctrl.Result{}, fmt.Errorf("adding finalizer: %w", err)
		}
		return ctrl.Result{Requeue: true}, nil
	}

	// ---- Reconcile sub-resources in dependency order ----

	if err := r.reconcileSecret(ctx, pg); err != nil {
		r.recordError(ctx, pg, "SecretFailed", err)
		pgmetrics.ReconcileTotal.WithLabelValues(pg.Namespace, pg.Name, "error").Inc()
		return ctrl.Result{}, err
	}

	if err := r.reconcileServices(ctx, pg); err != nil {
		r.recordError(ctx, pg, "ServiceFailed", err)
		pgmetrics.ReconcileTotal.WithLabelValues(pg.Namespace, pg.Name, "error").Inc()
		return ctrl.Result{}, err
	}

	if err := r.reconcileStatefulSet(ctx, pg); err != nil {
		r.recordError(ctx, pg, "StatefulSetFailed", err)
		pgmetrics.ReconcileTotal.WithLabelValues(pg.Namespace, pg.Name, "error").Inc()
		return ctrl.Result{}, err
	}

	if err := r.reconcileBackup(ctx, pg); err != nil {
		r.recordError(ctx, pg, "BackupFailed", err)
		pgmetrics.ReconcileTotal.WithLabelValues(pg.Namespace, pg.Name, "error").Inc()
		return ctrl.Result{}, err
	}

	if err := r.updateStatus(ctx, pg); err != nil {
		pgmetrics.ReconcileTotal.WithLabelValues(pg.Namespace, pg.Name, "error").Inc()
		return ctrl.Result{}, err
	}

	log.Info("reconciled successfully", "phase", pg.Status.Phase)
	pgmetrics.ReconcileTotal.WithLabelValues(pg.Namespace, pg.Name, "success").Inc()

	// Requeue after a fixed interval for drift detection even when no events arrive.
	return ctrl.Result{RequeueAfter: requeueAfter}, nil
}

// reconcileDelete handles cleanup when the CR is being deleted.
// We delete PVCs (which Kubernetes does not garbage-collect automatically)
// and any orphaned resources, then remove the finalizer.
func (r *PostgreSQLReconciler) reconcileDelete(ctx context.Context, pg *dbv1alpha1.PostgreSQL) error {
	log := log.FromContext(ctx)
	log.Info("handling deletion")

	if err := r.setPhase(ctx, pg, dbv1alpha1.PhaseTerminating); err != nil {
		return err
	}

	// Delete PVCs that were created by the StatefulSet volumeClaimTemplates.
	// These are NOT owned by the StatefulSet and will not be GC'd automatically.
	if err := r.deletePVCs(ctx, pg); err != nil {
		return fmt.Errorf("deleting PVCs: %w", err)
	}

	controllerutil.RemoveFinalizer(pg, finalizerName)
	if err := r.Update(ctx, pg); err != nil {
		return fmt.Errorf("removing finalizer: %w", err)
	}

	log.Info("finalizer removed, deletion complete")
	return nil
}

// reconcileSecret ensures the postgres superuser password Secret exists.
// The password is generated once and never rotated by the operator (a real
// operator would support rotation via a separate reconciliation path).
func (r *PostgreSQLReconciler) reconcileSecret(ctx context.Context, pg *dbv1alpha1.PostgreSQL) error {
	secret := &corev1.Secret{}
	err := r.Get(ctx, types.NamespacedName{
		Name:      builders.SecretName(pg),
		Namespace: pg.Namespace,
	}, secret)

	if apierrors.IsNotFound(err) {
		password, genErr := generatePassword(passwordLength)
		if genErr != nil {
			return fmt.Errorf("generating password: %w", genErr)
		}
		newSecret := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{
				Name:      builders.SecretName(pg),
				Namespace: pg.Namespace,
				Labels:    builders.CommonLabels(pg),
			},
			StringData: map[string]string{
				"password": password,
			},
		}
		if err := controllerutil.SetControllerReference(pg, newSecret, r.Scheme); err != nil {
			return err
		}
		return r.Create(ctx, newSecret)
	}
	return err
}

// reconcileServices ensures both the headless and ClusterIP services exist.
func (r *PostgreSQLReconciler) reconcileServices(ctx context.Context, pg *dbv1alpha1.PostgreSQL) error {
	for _, desired := range []*corev1.Service{
		builders.HeadlessService(pg),
		builders.ClientService(pg),
	} {
		if err := controllerutil.SetControllerReference(pg, desired, r.Scheme); err != nil {
			return err
		}
		existing := &corev1.Service{}
		err := r.Get(ctx, client.ObjectKeyFromObject(desired), existing)
		if apierrors.IsNotFound(err) {
			log.FromContext(ctx).Info("creating service", "name", desired.Name)
			if err := r.Create(ctx, desired); err != nil {
				return fmt.Errorf("creating service %s: %w", desired.Name, err)
			}
			continue
		}
		if err != nil {
			return err
		}
		// Patch only the mutable fields; preserves clusterIP assigned by Kubernetes.
		// MergeFrom computes a diff-only patch, avoiding resourceVersion conflicts
		// when two reconcile loops overlap.
		base := existing.DeepCopy()
		existing.Spec.Ports = desired.Spec.Ports
		existing.Spec.Selector = desired.Spec.Selector
		if err := r.Patch(ctx, existing, client.MergeFrom(base)); err != nil {
			return fmt.Errorf("patching service %s: %w", existing.Name, err)
		}
	}
	return nil
}

// reconcileStatefulSet creates or updates the StatefulSet.
// On version changes it updates the pod template image — the RollingUpdate strategy
// then handles the rolling restart.
func (r *PostgreSQLReconciler) reconcileStatefulSet(ctx context.Context, pg *dbv1alpha1.PostgreSQL) error {
	log := log.FromContext(ctx)

	desired, err := builders.StatefulSet(pg)
	if err != nil {
		return fmt.Errorf("building StatefulSet: %w", err)
	}
	if err := controllerutil.SetControllerReference(pg, desired, r.Scheme); err != nil {
		return err
	}

	existing := &appsv1.StatefulSet{}
	err = r.Get(ctx, client.ObjectKeyFromObject(desired), existing)
	if apierrors.IsNotFound(err) {
		log.Info("creating StatefulSet", "name", desired.Name)
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}

	// Detect version change — set phase to Upgrading for observability.
	existingImage := existing.Spec.Template.Spec.Containers[0].Image
	desiredImage := desired.Spec.Template.Spec.Containers[0].Image
	if existingImage != desiredImage {
		log.Info("version change detected", "from", existingImage, "to", desiredImage)
		if err := r.setPhase(ctx, pg, dbv1alpha1.PhaseUpgrading); err != nil {
			return err
		}
	}

	// Patch only mutable fields — replica count, image, resource limits.
	// volumeClaimTemplates are immutable after creation.
	base := existing.DeepCopy()
	existing.Spec.Replicas = desired.Spec.Replicas
	existing.Spec.Template = desired.Spec.Template
	existing.Spec.UpdateStrategy = desired.Spec.UpdateStrategy

	if err := r.Patch(ctx, existing, client.MergeFrom(base)); err != nil {
		return fmt.Errorf("patching StatefulSet: %w", err)
	}
	return nil
}

// reconcileBackup creates or deletes the backup CronJob based on spec.backup.enabled.
func (r *PostgreSQLReconciler) reconcileBackup(ctx context.Context, pg *dbv1alpha1.PostgreSQL) error {
	log := log.FromContext(ctx)

	cjName := builders.BackupCronJobName(pg)
	existing := &batchv1.CronJob{}
	err := r.Get(ctx, types.NamespacedName{Name: cjName, Namespace: pg.Namespace}, existing)

	if !pg.Spec.Backup.Enabled {
		// If backup is disabled, delete the CronJob if it exists.
		if err == nil {
			log.Info("backup disabled, deleting CronJob", "name", cjName)
			if delErr := r.Delete(ctx, existing); delErr != nil && !apierrors.IsNotFound(delErr) {
				return fmt.Errorf("deleting backup CronJob: %w", delErr)
			}
		}
		return nil
	}

	// Backup is enabled — validate schedule is set.
	if pg.Spec.Backup.Schedule == "" {
		return fmt.Errorf("backup.enabled is true but backup.schedule is empty")
	}

	desired := builders.BackupCronJob(pg)
	if err := controllerutil.SetControllerReference(pg, desired, r.Scheme); err != nil {
		return err
	}

	if apierrors.IsNotFound(err) {
		log.Info("creating backup CronJob", "name", cjName)
		return r.Create(ctx, desired)
	}
	if err != nil {
		return err
	}

	// Patch schedule and job template if they changed.
	base := existing.DeepCopy()
	existing.Spec.Schedule = desired.Spec.Schedule
	existing.Spec.JobTemplate = desired.Spec.JobTemplate
	if err := r.Patch(ctx, existing, client.MergeFrom(base)); err != nil {
		return fmt.Errorf("patching backup CronJob: %w", err)
	}
	return nil
}

// updateStatus reads the current StatefulSet state and writes it back to the CR status.
// Always called at the end of a successful reconciliation loop.
func (r *PostgreSQLReconciler) updateStatus(ctx context.Context, pg *dbv1alpha1.PostgreSQL) error {
	sts := &appsv1.StatefulSet{}
	if err := r.Get(ctx, types.NamespacedName{
		Name:      builders.StatefulSetName(pg),
		Namespace: pg.Namespace,
	}, sts); err != nil {
		return fmt.Errorf("reading StatefulSet for status: %w", err)
	}

	// Take a snapshot of the current status to compare before patching.
	patch := client.MergeFrom(pg.DeepCopy())

	pg.Status.ReadyReplicas = sts.Status.ReadyReplicas
	pg.Status.StatefulSetName = sts.Name
	pg.Status.ServiceName = builders.ServiceName(pg)
	pg.Status.HeadlessServiceName = builders.HeadlessServiceName(pg)
	pg.Status.CurrentVersion = pg.Spec.Version
	pg.Status.ObservedGeneration = pg.Generation

	if pg.Spec.Backup.Enabled {
		pg.Status.BackupCronJobName = builders.BackupCronJobName(pg)
	} else {
		pg.Status.BackupCronJobName = ""
	}

	// Compute phase from StatefulSet replica counts.
	desired := pg.Spec.Replicas
	ready := sts.Status.ReadyReplicas
	switch {
	case ready == 0:
		pg.Status.Phase = dbv1alpha1.PhaseInitializing
	case ready < desired:
		pg.Status.Phase = dbv1alpha1.PhaseRunning // degraded but partially available
	default:
		pg.Status.Phase = dbv1alpha1.PhaseRunning
	}

	setCondition(pg, dbv1alpha1.ConditionTypeReady, ready >= desired)
	setCondition(pg, dbv1alpha1.ConditionTypeAvailable, ready > 0)
	setCondition(pg, dbv1alpha1.ConditionTypeDegraded, ready < desired)

	// Update Prometheus gauges.
	pgmetrics.ReadyReplicas.WithLabelValues(pg.Namespace, pg.Name).Set(float64(ready))
	pgmetrics.ClusterPhase.Reset() // clear stale phase labels before setting new one
	pgmetrics.ClusterPhase.WithLabelValues(pg.Namespace, pg.Name, string(pg.Status.Phase)).Set(1)

	if err := r.Status().Patch(ctx, pg, patch); err != nil {
		return fmt.Errorf("patching status: %w", err)
	}
	return nil
}

// deletePVCs removes the PVCs created by the StatefulSet's volumeClaimTemplates.
// These follow the naming convention: <volume-name>-<statefulset-name>-<ordinal>
func (r *PostgreSQLReconciler) deletePVCs(ctx context.Context, pg *dbv1alpha1.PostgreSQL) error {
	log := log.FromContext(ctx)
	pvcList := &corev1.PersistentVolumeClaimList{}

	if err := r.List(ctx, pvcList,
		client.InNamespace(pg.Namespace),
		client.MatchingLabels(builders.SelectorLabels(pg)),
	); err != nil {
		return err
	}

	for i := range pvcList.Items {
		pvc := &pvcList.Items[i]
		log.Info("deleting PVC", "name", pvc.Name)
		if err := r.Delete(ctx, pvc); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	return nil
}

// recordError updates the cluster phase to Failed and logs the error.
func (r *PostgreSQLReconciler) recordError(ctx context.Context, pg *dbv1alpha1.PostgreSQL, reason string, err error) {
	log.FromContext(ctx).Error(err, "reconciliation error", "reason", reason)
	_ = r.setPhase(ctx, pg, dbv1alpha1.PhaseFailed)
}

// setPhase is a targeted status patch that only updates the phase field.
// Using a patch instead of a full Update prevents overwriting concurrent status changes.
func (r *PostgreSQLReconciler) setPhase(ctx context.Context, pg *dbv1alpha1.PostgreSQL, phase dbv1alpha1.Phase) error {
	patch := client.MergeFrom(pg.DeepCopy())
	pg.Status.Phase = phase
	return r.Status().Patch(ctx, pg, patch)
}

// setCondition upserts a metav1.Condition on the CR status.
func setCondition(pg *dbv1alpha1.PostgreSQL, condType string, ok bool) {
	status := metav1.ConditionFalse
	reason := "NotReady"
	if ok {
		status = metav1.ConditionTrue
		reason = "Ready"
	}

	cond := metav1.Condition{
		Type:               condType,
		Status:             status,
		Reason:             reason,
		LastTransitionTime: metav1.Now(),
		ObservedGeneration: pg.Generation,
	}

	for i, c := range pg.Status.Conditions {
		if c.Type == condType {
			if c.Status == status {
				// No transition — preserve the original LastTransitionTime.
				cond.LastTransitionTime = c.LastTransitionTime
			}
			pg.Status.Conditions[i] = cond
			return
		}
	}
	pg.Status.Conditions = append(pg.Status.Conditions, cond)
}

// generatePassword returns a cryptographically random URL-safe base64 string.
func generatePassword(length int) (string, error) {
	b := make([]byte, length)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(b)[:length], nil
}

// SetupWithManager registers the controller and sets up ownership watches.
// Owns() means the controller re-queues when any owned resource changes —
// this is the self-healing mechanism.
func (r *PostgreSQLReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&dbv1alpha1.PostgreSQL{}).
		Owns(&appsv1.StatefulSet{}).
		Owns(&corev1.Service{}).
		Owns(&corev1.Secret{}).
		Owns(&batchv1.CronJob{}).
		Complete(r)
}
