// Package metrics registers Prometheus metrics for the postgres-operator controller.
// All metrics are registered against the controller-runtime default registry,
// which is exposed at /metrics by the manager's built-in HTTP server.
package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"sigs.k8s.io/controller-runtime/pkg/metrics"
)

var (
	// ReconcileTotal counts every reconcile invocation, labelled by outcome.
	ReconcileTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "postgres_operator",
			Name:      "reconcile_total",
			Help:      "Total number of reconcile calls, partitioned by result.",
		},
		[]string{"namespace", "name", "result"}, // result: success | error | requeue
	)

	// ReconcileDuration tracks how long each reconcile loop takes.
	ReconcileDuration = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Namespace: "postgres_operator",
			Name:      "reconcile_duration_seconds",
			Help:      "Reconcile loop duration in seconds.",
			Buckets:   prometheus.DefBuckets,
		},
		[]string{"namespace", "name"},
	)

	// ClusterPhase exposes the current phase of each cluster as a gauge.
	// Value is always 1; the phase is carried in the label.
	ClusterPhase = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Namespace: "postgres_operator",
			Name:      "cluster_phase",
			Help:      "Current phase of each PostgreSQL cluster (value=1, phase in label).",
		},
		[]string{"namespace", "name", "phase"},
	)

	// ReadyReplicas tracks the number of ready replicas per cluster.
	ReadyReplicas = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Namespace: "postgres_operator",
			Name:      "ready_replicas",
			Help:      "Number of ready replicas per PostgreSQL cluster.",
		},
		[]string{"namespace", "name"},
	)

	// BackupJobsTotal counts backup CronJob runs, labelled by outcome.
	BackupJobsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Namespace: "postgres_operator",
			Name:      "backup_jobs_total",
			Help:      "Total backup jobs run, partitioned by result.",
		},
		[]string{"namespace", "name", "result"},
	)
)

func init() {
	metrics.Registry.MustRegister(
		ReconcileTotal,
		ReconcileDuration,
		ClusterPhase,
		ReadyReplicas,
		BackupJobsTotal,
	)
}
