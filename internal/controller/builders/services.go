package builders

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	dbv1alpha1 "github.com/soheil/postgres-operator/api/v1alpha1"
)

const postgresPort = 5432

// HeadlessServiceName returns the canonical headless service name for a cluster.
// The StatefulSet references this name so that pods get stable DNS entries:
//
//	<pod-name>.<headless-svc>.<namespace>.svc.cluster.local
func HeadlessServiceName(pg *dbv1alpha1.PostgreSQL) string {
	return pg.Name + "-headless"
}

// ServiceName returns the canonical ClusterIP service name.
func ServiceName(pg *dbv1alpha1.PostgreSQL) string {
	return pg.Name
}

// HeadlessService builds the headless Service (clusterIP: None) used by the StatefulSet
// to provide stable per-pod DNS. It is not suitable for client connections.
func HeadlessService(pg *dbv1alpha1.PostgreSQL) *corev1.Service {
	labels := CommonLabels(pg)
	selector := SelectorLabels(pg)

	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      HeadlessServiceName(pg),
			Namespace: pg.Namespace,
			Labels:    labels,
		},
		Spec: corev1.ServiceSpec{
			// ClusterIP: None makes it a headless service; DNS returns individual pod IPs.
			ClusterIP:                "None",
			Selector:                 selector,
			PublishNotReadyAddresses: true, // expose pods before they are ready (important for init)
			Ports: []corev1.ServicePort{
				{
					Name:       "postgres",
					Port:       postgresPort,
					TargetPort: intstr.FromInt(postgresPort),
					Protocol:   corev1.ProtocolTCP,
				},
			},
		},
	}
	return svc
}

// ClientService builds the standard ClusterIP Service for application traffic.
// Clients connect to this stable virtual IP and kube-proxy load-balances across ready pods.
func ClientService(pg *dbv1alpha1.PostgreSQL) *corev1.Service {
	labels := CommonLabels(pg)
	selector := SelectorLabels(pg)

	svc := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      ServiceName(pg),
			Namespace: pg.Namespace,
			Labels:    labels,
		},
		Spec: corev1.ServiceSpec{
			Type:     corev1.ServiceTypeClusterIP,
			Selector: selector,
			Ports: []corev1.ServicePort{
				{
					Name:       "postgres",
					Port:       postgresPort,
					TargetPort: intstr.FromInt(postgresPort),
					Protocol:   corev1.ProtocolTCP,
				},
			},
		},
	}
	return svc
}
