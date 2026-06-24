package builders

import (
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	dbv1alpha1 "github.com/soheil/postgres-operator/api/v1alpha1"
)

const (
	// DataVolumeName is the PVC volume template name inside the StatefulSet.
	DataVolumeName = "data"
	// PGDataPath is the directory inside the mount where Postgres stores data.
	// The /pgdata suffix is required: the postgres Docker image refuses to init
	// if PGDATA is the root of a volume (it may contain lost+found).
	PGDataPath = "/var/lib/postgresql/data/pgdata"
)

// StatefulSetName returns the canonical StatefulSet name.
func StatefulSetName(pg *dbv1alpha1.PostgreSQL) string {
	return pg.Name
}

// SecretName returns the name of the Secret holding the postgres superuser password.
func SecretName(pg *dbv1alpha1.PostgreSQL) string {
	return pg.Name + "-postgres-secret"
}

// StatefulSet builds the StatefulSet for a PostgreSQL cluster.
//
// Key design choices:
//   - podManagementPolicy: Parallel — pods start/stop concurrently. Fine for this
//     single-primary demo; a true HA setup (Patroni, Repmgr) would use OrderedReady.
//   - updateStrategy: RollingUpdate with maxUnavailable=1 for controlled version upgrades.
//   - volumeClaimTemplates: one PVC per pod. PVCs survive pod deletion and are
//     reattached when the pod is rescheduled.
func StatefulSet(pg *dbv1alpha1.PostgreSQL) (*appsv1.StatefulSet, error) {
	labels := CommonLabels(pg)
	selector := SelectorLabels(pg)

	storageQty, err := resource.ParseQuantity(pg.Spec.StorageSize)
	if err != nil {
		return nil, err
	}

	image := "postgres:" + pg.Spec.Version + "-alpine"

	resourceReqs, err := buildResourceRequirements(pg.Spec.Resources)
	if err != nil {
		return nil, err
	}

	pvcTemplate := corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name:   DataVolumeName,
			Labels: labels,
		},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources: corev1.VolumeResourceRequirements{
				Requests: corev1.ResourceList{
					corev1.ResourceStorage: storageQty,
				},
			},
		},
	}
	if pg.Spec.StorageClassName != nil {
		pvcTemplate.Spec.StorageClassName = pg.Spec.StorageClassName
	}

	maxUnavailable := intstr.FromInt32(1)

	sts := &appsv1.StatefulSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      StatefulSetName(pg),
			Namespace: pg.Namespace,
			Labels:    labels,
		},
		Spec: appsv1.StatefulSetSpec{
			Replicas:            &pg.Spec.Replicas,
			ServiceName:         HeadlessServiceName(pg),
			PodManagementPolicy: appsv1.ParallelPodManagement,
			Selector: &metav1.LabelSelector{
				MatchLabels: selector,
			},
			UpdateStrategy: appsv1.StatefulSetUpdateStrategy{
				Type: appsv1.RollingUpdateStatefulSetStrategyType,
				RollingUpdate: &appsv1.RollingUpdateStatefulSetStrategy{
					MaxUnavailable: &maxUnavailable,
				},
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labels,
				},
				Spec: corev1.PodSpec{
					// Spread pods across nodes for availability when running >1 replica.
					TopologySpreadConstraints: []corev1.TopologySpreadConstraint{
						{
							MaxSkew:           1,
							TopologyKey:       "kubernetes.io/hostname",
							WhenUnsatisfiable: corev1.ScheduleAnyway,
							LabelSelector: &metav1.LabelSelector{
								MatchLabels: selector,
							},
						},
					},
					Containers: []corev1.Container{
						{
							Name:      "postgres",
							Image:     image,
							Resources: resourceReqs,
							Ports: []corev1.ContainerPort{
								{
									Name:          "postgres",
									ContainerPort: postgresPort,
									Protocol:      corev1.ProtocolTCP,
								},
							},
							Env: []corev1.EnvVar{
								{
									Name: "POSTGRES_PASSWORD",
									ValueFrom: &corev1.EnvVarSource{
										SecretKeyRef: &corev1.SecretKeySelector{
											LocalObjectReference: corev1.LocalObjectReference{
												Name: SecretName(pg),
											},
											Key: "password",
										},
									},
								},
								{
									Name:  "POSTGRES_DB",
									Value: pg.Spec.DatabaseName,
								},
								{
									Name:  "PGDATA",
									Value: PGDataPath,
								},
							},
							VolumeMounts: []corev1.VolumeMount{
								{
									Name:      DataVolumeName,
									MountPath: "/var/lib/postgresql/data",
								},
							},
							ReadinessProbe: &corev1.Probe{
								ProbeHandler: corev1.ProbeHandler{
									Exec: &corev1.ExecAction{
										Command: []string{
											"pg_isready",
											"-U", "postgres",
											"-d", pg.Spec.DatabaseName,
										},
									},
								},
								InitialDelaySeconds: 10,
								PeriodSeconds:       5,
								FailureThreshold:    6,
							},
							LivenessProbe: &corev1.Probe{
								ProbeHandler: corev1.ProbeHandler{
									Exec: &corev1.ExecAction{
										Command: []string{
											"pg_isready",
											"-U", "postgres",
										},
									},
								},
								InitialDelaySeconds: 30,
								PeriodSeconds:       10,
								FailureThreshold:    3,
							},
						},
					},
				},
			},
			VolumeClaimTemplates: []corev1.PersistentVolumeClaim{pvcTemplate},
		},
	}

	return sts, nil
}

func buildResourceRequirements(spec *dbv1alpha1.ResourceRequirementsSpec) (corev1.ResourceRequirements, error) {
	reqs := corev1.ResourceRequirements{}
	if spec == nil {
		return reqs, nil
	}

	requests := corev1.ResourceList{}
	limits := corev1.ResourceList{}

	parse := func(val string, key corev1.ResourceName, list corev1.ResourceList) error {
		if val == "" {
			return nil
		}
		q, err := resource.ParseQuantity(val)
		if err != nil {
			return err
		}
		list[key] = q
		return nil
	}

	if err := parse(spec.RequestsCPU, corev1.ResourceCPU, requests); err != nil {
		return reqs, err
	}
	if err := parse(spec.RequestsMemory, corev1.ResourceMemory, requests); err != nil {
		return reqs, err
	}
	if err := parse(spec.LimitsCPU, corev1.ResourceCPU, limits); err != nil {
		return reqs, err
	}
	if err := parse(spec.LimitsMemory, corev1.ResourceMemory, limits); err != nil {
		return reqs, err
	}

	if len(requests) > 0 {
		reqs.Requests = requests
	}
	if len(limits) > 0 {
		reqs.Limits = limits
	}
	return reqs, nil
}
