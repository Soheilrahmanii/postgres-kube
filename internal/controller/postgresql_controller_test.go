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
	"fmt"
	"sync/atomic"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	dbv1alpha1 "github.com/soheil/postgres-operator/api/v1alpha1"
	"github.com/soheil/postgres-operator/internal/controller/builders"
)

// nameCounter ensures each test spec gets a unique resource name, preventing
// cross-test pollution when the manager is running in the background.
var nameCounter int64

func uniquePGName() string {
	return fmt.Sprintf("pg-test-%d", atomic.AddInt64(&nameCounter, 1))
}

// timeout / poll interval used in Eventually calls throughout all tests.
const (
	timeout  = 15 * time.Second
	interval = 250 * time.Millisecond
)

// newPostgreSQL builds a minimal PostgreSQL CR for use in tests.
func newPostgreSQL(name, namespace string) *dbv1alpha1.PostgreSQL { //nolint:unparam
	return &dbv1alpha1.PostgreSQL{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: dbv1alpha1.PostgreSQLSpec{
			Replicas:     1,
			Version:      "16",
			StorageSize:  "1Gi",
			DatabaseName: "testdb",
		},
	}
}

// createPG creates the given CR and returns a cleanup function that deletes it.
// The cleanup waits until the object is fully gone (finalizer removed) so
// subsequent tests start with a clean slate.
func createPG(ctx context.Context, pg *dbv1alpha1.PostgreSQL) func() {
	ExpectWithOffset(1, k8sClient.Create(ctx, pg)).To(Succeed())
	return func() {
		_ = k8sClient.Delete(ctx, pg)
		EventuallyWithOffset(1, func() bool {
			err := k8sClient.Get(ctx, client.ObjectKeyFromObject(pg), &dbv1alpha1.PostgreSQL{})
			return apierrors.IsNotFound(err)
		}, timeout, interval).Should(BeTrue(), "timed out waiting for CR deletion")
	}
}

// lookupNN is shorthand for a NamespacedName lookup key.
func lookupNN(name, ns string) types.NamespacedName { //nolint:unparam
	return types.NamespacedName{Name: name, Namespace: ns}
}

// ─────────────────────────────────────────────────────────────────────────────

var _ = Describe("PostgreSQL Controller", func() {
	const ns = "default"

	// ── Basic lifecycle ───────────────────────────────────────────────────────
	Describe("Basic lifecycle", func() {
		var (
			pgName  string
			pg      *dbv1alpha1.PostgreSQL
			cleanup func()
		)

		BeforeEach(func() {
			pgName = uniquePGName()
			pg = newPostgreSQL(pgName, ns)
			cleanup = createPG(ctx, pg)
		})

		AfterEach(func() { cleanup() })

		It("adds a finalizer to the CR", func() {
			Eventually(func() bool {
				fresh := &dbv1alpha1.PostgreSQL{}
				if err := k8sClient.Get(ctx, lookupNN(pgName, ns), fresh); err != nil {
					return false
				}
				for _, f := range fresh.Finalizers {
					if f == finalizerName {
						return true
					}
				}
				return false
			}, timeout, interval).Should(BeTrue())
		})

		It("creates a Secret with a postgres password", func() {
			secretName := builders.SecretName(pg)
			Eventually(func() bool {
				secret := &corev1.Secret{}
				if err := k8sClient.Get(ctx, lookupNN(secretName, ns), secret); err != nil {
					return false
				}
				_, hasKey := secret.Data["password"]
				return hasKey && len(secret.Data["password"]) > 0
			}, timeout, interval).Should(BeTrue())
		})

		It("creates a headless Service with ClusterIP None", func() {
			Eventually(func() bool {
				svc := &corev1.Service{}
				if err := k8sClient.Get(ctx, lookupNN(builders.HeadlessServiceName(pg), ns), svc); err != nil {
					return false
				}
				return svc.Spec.ClusterIP == "None" && svc.Spec.PublishNotReadyAddresses
			}, timeout, interval).Should(BeTrue())
		})

		It("creates a ClusterIP Service on port 5432", func() {
			Eventually(func() bool {
				svc := &corev1.Service{}
				if err := k8sClient.Get(ctx, lookupNN(builders.ServiceName(pg), ns), svc); err != nil {
					return false
				}
				if svc.Spec.Type != corev1.ServiceTypeClusterIP || svc.Spec.ClusterIP == "None" {
					return false
				}
				for _, p := range svc.Spec.Ports {
					if p.Port == 5432 {
						return true
					}
				}
				return false
			}, timeout, interval).Should(BeTrue())
		})

		It("creates a StatefulSet with the correct image and replica count", func() {
			Eventually(func() bool {
				sts := &appsv1.StatefulSet{}
				if err := k8sClient.Get(ctx, lookupNN(builders.StatefulSetName(pg), ns), sts); err != nil {
					return false
				}
				if sts.Spec.Replicas == nil || *sts.Spec.Replicas != 1 {
					return false
				}
				wantImage := "postgres:16-alpine"
				return sts.Spec.Template.Spec.Containers[0].Image == wantImage
			}, timeout, interval).Should(BeTrue())
		})

		It("configures the StatefulSet with a data volume claim template", func() {
			Eventually(func() bool {
				sts := &appsv1.StatefulSet{}
				if err := k8sClient.Get(ctx, lookupNN(builders.StatefulSetName(pg), ns), sts); err != nil {
					return false
				}
				for _, vct := range sts.Spec.VolumeClaimTemplates {
					if vct.Name == builders.DataVolumeName {
						storage := vct.Spec.Resources.Requests[corev1.ResourceStorage]
						return storage.String() == "1Gi"
					}
				}
				return false
			}, timeout, interval).Should(BeTrue())
		})

		It("sets PGDATA env var inside the postgres container", func() {
			Eventually(func() bool {
				sts := &appsv1.StatefulSet{}
				if err := k8sClient.Get(ctx, lookupNN(builders.StatefulSetName(pg), ns), sts); err != nil {
					return false
				}
				for _, e := range sts.Spec.Template.Spec.Containers[0].Env {
					if e.Name == "PGDATA" && e.Value == builders.PGDataPath {
						return true
					}
				}
				return false
			}, timeout, interval).Should(BeTrue())
		})

		It("populates status fields after first reconciliation", func() {
			Eventually(func() bool {
				fresh := &dbv1alpha1.PostgreSQL{}
				if err := k8sClient.Get(ctx, lookupNN(pgName, ns), fresh); err != nil {
					return false
				}
				return fresh.Status.StatefulSetName == pgName &&
					fresh.Status.ServiceName == pgName &&
					fresh.Status.HeadlessServiceName == pgName+"-headless" &&
					fresh.Status.CurrentVersion == "16" &&
					fresh.Status.ObservedGeneration > 0
			}, timeout, interval).Should(BeTrue())
		})

		It("sets the cluster phase to Initializing or Running", func() {
			Eventually(func() bool {
				fresh := &dbv1alpha1.PostgreSQL{}
				if err := k8sClient.Get(ctx, lookupNN(pgName, ns), fresh); err != nil {
					return false
				}
				return fresh.Status.Phase == dbv1alpha1.PhaseInitializing ||
					fresh.Status.Phase == dbv1alpha1.PhaseRunning
			}, timeout, interval).Should(BeTrue())
		})

		It("records Ready and Available conditions on the CR", func() {
			Eventually(func() bool {
				fresh := &dbv1alpha1.PostgreSQL{}
				if err := k8sClient.Get(ctx, lookupNN(pgName, ns), fresh); err != nil {
					return false
				}
				hasReady, hasAvailable := false, false
				for _, c := range fresh.Status.Conditions {
					if c.Type == dbv1alpha1.ConditionTypeReady {
						hasReady = true
					}
					if c.Type == dbv1alpha1.ConditionTypeAvailable {
						hasAvailable = true
					}
				}
				return hasReady && hasAvailable
			}, timeout, interval).Should(BeTrue())
		})

		It("sets controller OwnerReference on the StatefulSet", func() {
			Eventually(func() bool {
				sts := &appsv1.StatefulSet{}
				if err := k8sClient.Get(ctx, lookupNN(builders.StatefulSetName(pg), ns), sts); err != nil {
					return false
				}
				for _, ref := range sts.OwnerReferences {
					if ref.Kind == "PostgreSQL" && ref.Name == pgName && *ref.Controller {
						return true
					}
				}
				return false
			}, timeout, interval).Should(BeTrue())
		})

		It("sets controller OwnerReference on both Services", func() {
			for _, svcName := range []string{builders.ServiceName(pg), builders.HeadlessServiceName(pg)} {
				name := svcName
				Eventually(func() bool {
					svc := &corev1.Service{}
					if err := k8sClient.Get(ctx, lookupNN(name, ns), svc); err != nil {
						return false
					}
					for _, ref := range svc.OwnerReferences {
						if ref.Kind == "PostgreSQL" && ref.Name == pgName && *ref.Controller {
							return true
						}
					}
					return false
				}, timeout, interval).Should(BeTrue(), "expected OwnerReference on service %s", name)
			}
		})

		It("does not create a backup CronJob when backup is disabled", func() {
			// Give the reconciler time to run, then assert the CronJob is absent.
			Consistently(func() bool {
				cj := &batchv1.CronJob{}
				err := k8sClient.Get(ctx, lookupNN(builders.BackupCronJobName(pg), ns), cj)
				return apierrors.IsNotFound(err)
			}, 5*time.Second, interval).Should(BeTrue())
		})
	})

	// ── Idempotency ───────────────────────────────────────────────────────────
	Describe("Idempotency", func() {
		var (
			pgName  string
			pg      *dbv1alpha1.PostgreSQL
			cleanup func()
		)

		BeforeEach(func() {
			pgName = uniquePGName()
			pg = newPostgreSQL(pgName, ns)
			cleanup = createPG(ctx, pg)
			// Wait for first reconcile to complete.
			Eventually(func() bool {
				sts := &appsv1.StatefulSet{}
				return k8sClient.Get(ctx, lookupNN(pgName, ns), sts) == nil
			}, timeout, interval).Should(BeTrue())
		})

		AfterEach(func() { cleanup() })

		It("does not error on repeated reconciliations", func() {
			r := &PostgreSQLReconciler{Client: k8sClient, Scheme: testScheme}
			req := reconcile.Request{NamespacedName: types.NamespacedName{Name: pgName, Namespace: ns}}
			for i := 0; i < 5; i++ {
				_, err := r.Reconcile(ctx, req)
				Expect(err).NotTo(HaveOccurred())
			}
		})
	})

	// ── Self-healing ─────────────────────────────────────────────────────────
	Describe("Self-healing", func() {
		var (
			pgName  string
			pg      *dbv1alpha1.PostgreSQL
			cleanup func()
		)

		BeforeEach(func() {
			pgName = uniquePGName()
			pg = newPostgreSQL(pgName, ns)
			cleanup = createPG(ctx, pg)
			// Wait until the StatefulSet is created before testing its deletion.
			Eventually(func() bool {
				sts := &appsv1.StatefulSet{}
				return k8sClient.Get(ctx, lookupNN(pgName, ns), sts) == nil
			}, timeout, interval).Should(BeTrue())
		})

		AfterEach(func() { cleanup() })

		It("recreates a manually deleted StatefulSet", func() {
			sts := &appsv1.StatefulSet{}
			Expect(k8sClient.Get(ctx, lookupNN(pgName, ns), sts)).To(Succeed())
			uid := sts.UID

			Expect(k8sClient.Delete(ctx, sts)).To(Succeed())

			// The manager's Owns() watch triggers a re-queue; the controller recreates it.
			Eventually(func() bool {
				fresh := &appsv1.StatefulSet{}
				if err := k8sClient.Get(ctx, lookupNN(pgName, ns), fresh); err != nil {
					return false
				}
				return fresh.UID != uid // new object, different UID
			}, timeout, interval).Should(BeTrue())
		})

		It("recreates a manually deleted headless Service", func() {
			svc := &corev1.Service{}
			Expect(k8sClient.Get(ctx, lookupNN(builders.HeadlessServiceName(pg), ns), svc)).To(Succeed())
			uid := svc.UID

			Expect(k8sClient.Delete(ctx, svc)).To(Succeed())

			Eventually(func() bool {
				fresh := &corev1.Service{}
				if err := k8sClient.Get(ctx, lookupNN(builders.HeadlessServiceName(pg), ns), fresh); err != nil {
					return false
				}
				return fresh.UID != uid
			}, timeout, interval).Should(BeTrue())
		})
	})

	// ── Scaling ───────────────────────────────────────────────────────────────
	Describe("Scaling", func() {
		var (
			pgName  string
			pg      *dbv1alpha1.PostgreSQL
			cleanup func()
		)

		BeforeEach(func() {
			pgName = uniquePGName()
			pg = newPostgreSQL(pgName, ns)
			cleanup = createPG(ctx, pg)
			Eventually(func() bool {
				sts := &appsv1.StatefulSet{}
				return k8sClient.Get(ctx, lookupNN(pgName, ns), sts) == nil
			}, timeout, interval).Should(BeTrue())
		})

		AfterEach(func() { cleanup() })

		It("propagates a replica increase to the StatefulSet", func() {
			fresh := &dbv1alpha1.PostgreSQL{}
			Expect(k8sClient.Get(ctx, lookupNN(pgName, ns), fresh)).To(Succeed())

			patch := client.MergeFrom(fresh.DeepCopy())
			fresh.Spec.Replicas = 3
			Expect(k8sClient.Patch(ctx, fresh, patch)).To(Succeed())

			Eventually(func() int32 {
				sts := &appsv1.StatefulSet{}
				if err := k8sClient.Get(ctx, lookupNN(pgName, ns), sts); err != nil {
					return 0
				}
				if sts.Spec.Replicas == nil {
					return 0
				}
				return *sts.Spec.Replicas
			}, timeout, interval).Should(Equal(int32(3)))
		})

		It("propagates a replica decrease to the StatefulSet", func() {
			// Scale up first.
			fresh := &dbv1alpha1.PostgreSQL{}
			Expect(k8sClient.Get(ctx, lookupNN(pgName, ns), fresh)).To(Succeed())
			patch := client.MergeFrom(fresh.DeepCopy())
			fresh.Spec.Replicas = 2
			Expect(k8sClient.Patch(ctx, fresh, patch)).To(Succeed())

			Eventually(func() int32 {
				sts := &appsv1.StatefulSet{}
				if err := k8sClient.Get(ctx, lookupNN(pgName, ns), sts); err != nil {
					return 0
				}
				if sts.Spec.Replicas == nil {
					return 0
				}
				return *sts.Spec.Replicas
			}, timeout, interval).Should(Equal(int32(2)))

			// Now scale back down.
			Expect(k8sClient.Get(ctx, lookupNN(pgName, ns), fresh)).To(Succeed())
			patch = client.MergeFrom(fresh.DeepCopy())
			fresh.Spec.Replicas = 1
			Expect(k8sClient.Patch(ctx, fresh, patch)).To(Succeed())

			Eventually(func() int32 {
				sts := &appsv1.StatefulSet{}
				if err := k8sClient.Get(ctx, lookupNN(pgName, ns), sts); err != nil {
					return 0
				}
				if sts.Spec.Replicas == nil {
					return 0
				}
				return *sts.Spec.Replicas
			}, timeout, interval).Should(Equal(int32(1)))
		})
	})

	// ── Version upgrade ───────────────────────────────────────────────────────
	Describe("Version upgrade", func() {
		var (
			pgName  string
			pg      *dbv1alpha1.PostgreSQL
			cleanup func()
		)

		BeforeEach(func() {
			pgName = uniquePGName()
			pg = newPostgreSQL(pgName, ns)
			cleanup = createPG(ctx, pg)
			Eventually(func() bool {
				sts := &appsv1.StatefulSet{}
				return k8sClient.Get(ctx, lookupNN(pgName, ns), sts) == nil
			}, timeout, interval).Should(BeTrue())
		})

		AfterEach(func() { cleanup() })

		It("updates the StatefulSet container image when version changes", func() {
			fresh := &dbv1alpha1.PostgreSQL{}
			Expect(k8sClient.Get(ctx, lookupNN(pgName, ns), fresh)).To(Succeed())

			patch := client.MergeFrom(fresh.DeepCopy())
			fresh.Spec.Version = "15"
			Expect(k8sClient.Patch(ctx, fresh, patch)).To(Succeed())

			Eventually(func() string {
				sts := &appsv1.StatefulSet{}
				if err := k8sClient.Get(ctx, lookupNN(pgName, ns), sts); err != nil {
					return ""
				}
				return sts.Spec.Template.Spec.Containers[0].Image
			}, timeout, interval).Should(Equal("postgres:15-alpine"))
		})

		It("updates status.currentVersion after a version change", func() {
			fresh := &dbv1alpha1.PostgreSQL{}
			Expect(k8sClient.Get(ctx, lookupNN(pgName, ns), fresh)).To(Succeed())

			patch := client.MergeFrom(fresh.DeepCopy())
			fresh.Spec.Version = "14"
			Expect(k8sClient.Patch(ctx, fresh, patch)).To(Succeed())

			Eventually(func() string {
				updated := &dbv1alpha1.PostgreSQL{}
				if err := k8sClient.Get(ctx, lookupNN(pgName, ns), updated); err != nil {
					return ""
				}
				return updated.Status.CurrentVersion
			}, timeout, interval).Should(Equal("14"))
		})
	})

	// ── Backup ────────────────────────────────────────────────────────────────
	Describe("Backup CronJob", func() {
		var (
			pgName  string
			cleanup func()
		)

		AfterEach(func() { cleanup() })

		It("creates a CronJob when backup is enabled", func() {
			pgName = uniquePGName()
			pg := newPostgreSQL(pgName, ns)
			pg.Spec.Backup = dbv1alpha1.BackupSpec{
				Enabled:         true,
				Schedule:        "0 3 * * *",
				StorageLocation: "s3://test-bucket/pg",
			}
			cleanup = createPG(ctx, pg)

			Eventually(func() bool {
				cj := &batchv1.CronJob{}
				if err := k8sClient.Get(ctx, lookupNN(builders.BackupCronJobName(pg), ns), cj); err != nil {
					return false
				}
				return cj.Spec.Schedule == "0 3 * * *" &&
					cj.Spec.ConcurrencyPolicy == batchv1.ForbidConcurrent
			}, timeout, interval).Should(BeTrue())
		})

		It("sets the backup CronJob name in status when backup is enabled", func() {
			pgName = uniquePGName()
			pg := newPostgreSQL(pgName, ns)
			pg.Spec.Backup = dbv1alpha1.BackupSpec{
				Enabled:  true,
				Schedule: "0 4 * * *",
			}
			cleanup = createPG(ctx, pg)

			Eventually(func() string {
				fresh := &dbv1alpha1.PostgreSQL{}
				if err := k8sClient.Get(ctx, lookupNN(pgName, ns), fresh); err != nil {
					return ""
				}
				return fresh.Status.BackupCronJobName
			}, timeout, interval).Should(Equal(builders.BackupCronJobName(pg)))
		})

		It("deletes the CronJob when backup is disabled after being enabled", func() {
			pgName = uniquePGName()
			pg := newPostgreSQL(pgName, ns)
			pg.Spec.Backup = dbv1alpha1.BackupSpec{
				Enabled:  true,
				Schedule: "0 5 * * *",
			}
			cleanup = createPG(ctx, pg)

			cjName := builders.BackupCronJobName(pg)

			// Wait for the CronJob to appear.
			Eventually(func() bool {
				return k8sClient.Get(ctx, lookupNN(cjName, ns), &batchv1.CronJob{}) == nil
			}, timeout, interval).Should(BeTrue())

			// Disable backup.
			fresh := &dbv1alpha1.PostgreSQL{}
			Expect(k8sClient.Get(ctx, lookupNN(pgName, ns), fresh)).To(Succeed())
			patch := client.MergeFrom(fresh.DeepCopy())
			fresh.Spec.Backup.Enabled = false
			Expect(k8sClient.Patch(ctx, fresh, patch)).To(Succeed())

			// CronJob should be gone.
			Eventually(func() bool {
				err := k8sClient.Get(ctx, lookupNN(cjName, ns), &batchv1.CronJob{})
				return apierrors.IsNotFound(err)
			}, timeout, interval).Should(BeTrue())
		})

		It("updates the CronJob schedule when it changes", func() {
			pgName = uniquePGName()
			pg := newPostgreSQL(pgName, ns)
			pg.Spec.Backup = dbv1alpha1.BackupSpec{
				Enabled:  true,
				Schedule: "0 6 * * *",
			}
			cleanup = createPG(ctx, pg)

			cjName := builders.BackupCronJobName(pg)
			Eventually(func() bool {
				return k8sClient.Get(ctx, lookupNN(cjName, ns), &batchv1.CronJob{}) == nil
			}, timeout, interval).Should(BeTrue())

			fresh := &dbv1alpha1.PostgreSQL{}
			Expect(k8sClient.Get(ctx, lookupNN(pgName, ns), fresh)).To(Succeed())
			patch := client.MergeFrom(fresh.DeepCopy())
			fresh.Spec.Backup.Schedule = "0 12 * * *"
			Expect(k8sClient.Patch(ctx, fresh, patch)).To(Succeed())

			Eventually(func() string {
				cj := &batchv1.CronJob{}
				if err := k8sClient.Get(ctx, lookupNN(cjName, ns), cj); err != nil {
					return ""
				}
				return cj.Spec.Schedule
			}, timeout, interval).Should(Equal("0 12 * * *"))
		})
	})

	// ── Deletion and finalizer ─────────────────────────────────────────────────
	Describe("Deletion", func() {
		It("removes the CR after the finalizer cleanup runs", func() {
			pgName := uniquePGName()
			pg := newPostgreSQL(pgName, ns)
			Expect(k8sClient.Create(ctx, pg)).To(Succeed())

			// Wait for finalizer to be present before deleting.
			Eventually(func() bool {
				fresh := &dbv1alpha1.PostgreSQL{}
				if err := k8sClient.Get(ctx, lookupNN(pgName, ns), fresh); err != nil {
					return false
				}
				for _, f := range fresh.Finalizers {
					if f == finalizerName {
						return true
					}
				}
				return false
			}, timeout, interval).Should(BeTrue())

			Expect(k8sClient.Delete(ctx, pg)).To(Succeed())

			// After the controller runs reconcileDelete and removes the finalizer,
			// Kubernetes deletes the object. The CR must eventually disappear.
			Eventually(func() bool {
				err := k8sClient.Get(ctx, lookupNN(pgName, ns), &dbv1alpha1.PostgreSQL{})
				return apierrors.IsNotFound(err)
			}, timeout, interval).Should(BeTrue())
		})

		It("clears the BackupCronJobName status field when backup is disabled before deletion", func() {
			pgName := uniquePGName()
			pg := newPostgreSQL(pgName, ns)
			pg.Spec.Backup = dbv1alpha1.BackupSpec{Enabled: true, Schedule: "0 1 * * *"}
			Expect(k8sClient.Create(ctx, pg)).To(Succeed())

			// Wait for CronJob.
			Eventually(func() bool {
				return k8sClient.Get(ctx, lookupNN(builders.BackupCronJobName(pg), ns), &batchv1.CronJob{}) == nil
			}, timeout, interval).Should(BeTrue())

			// Disable and wait for status to clear.
			fresh := &dbv1alpha1.PostgreSQL{}
			Expect(k8sClient.Get(ctx, lookupNN(pgName, ns), fresh)).To(Succeed())
			patch := client.MergeFrom(fresh.DeepCopy())
			fresh.Spec.Backup.Enabled = false
			Expect(k8sClient.Patch(ctx, fresh, patch)).To(Succeed())

			Eventually(func() string {
				updated := &dbv1alpha1.PostgreSQL{}
				if err := k8sClient.Get(ctx, lookupNN(pgName, ns), updated); err != nil {
					return "error"
				}
				return updated.Status.BackupCronJobName
			}, timeout, interval).Should(BeEmpty())

			// Cleanup.
			_ = k8sClient.Delete(ctx, pg)
			Eventually(func() bool {
				return apierrors.IsNotFound(k8sClient.Get(ctx, lookupNN(pgName, ns), &dbv1alpha1.PostgreSQL{}))
			}, timeout, interval).Should(BeTrue())
		})
	})
})
