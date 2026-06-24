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

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Phase describes the lifecycle state of the PostgreSQL cluster.
type Phase string

const (
	PhasePending      Phase = "Pending"
	PhaseInitializing Phase = "Initializing"
	PhaseRunning      Phase = "Running"
	PhaseUpgrading    Phase = "Upgrading"
	PhaseFailed       Phase = "Failed"
	PhaseTerminating  Phase = "Terminating"
)

// BackupSpec configures scheduled pg_dump backups.
type BackupSpec struct {
	// Enabled toggles the CronJob creation.
	// +kubebuilder:default=false
	Enabled bool `json:"enabled"`

	// Schedule is a standard cron expression (e.g. "0 2 * * *").
	// +optional
	Schedule string `json:"schedule,omitempty"`

	// StorageLocation is the target path for backups (e.g. "s3://my-bucket/postgres/").
	// The operator does not authenticate to any cloud provider; this string is
	// passed through to the backup Job container as-is.
	// +optional
	// +kubebuilder:default="s3://backups/postgres"
	StorageLocation string `json:"storageLocation,omitempty"`

	// RetentionDays controls how many days of backups to keep (informational).
	// +optional
	// +kubebuilder:default=7
	// +kubebuilder:validation:Minimum=1
	RetentionDays int32 `json:"retentionDays,omitempty"`
}

// ResourceRequirementsSpec mirrors a subset of corev1.ResourceRequirements
// to keep the CRD API package free of core type imports.
type ResourceRequirementsSpec struct {
	// +optional
	RequestsCPU string `json:"requestsCpu,omitempty"`
	// +optional
	RequestsMemory string `json:"requestsMemory,omitempty"`
	// +optional
	LimitsCPU string `json:"limitsCpu,omitempty"`
	// +optional
	LimitsMemory string `json:"limitsMemory,omitempty"`
}

// PostgreSQLSpec defines the desired state of a PostgreSQL cluster.
type PostgreSQLSpec struct {
	// Replicas is the desired number of PostgreSQL pods.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:default=1
	Replicas int32 `json:"replicas"`

	// Version is the PostgreSQL major version (e.g. "16").
	// The operator maps this to the official postgres:<version>-alpine image tag.
	// +kubebuilder:validation:Enum="14";"15";"16"
	// +kubebuilder:default="16"
	Version string `json:"version"`

	// StorageSize is the size of each PVC created for PostgreSQL data.
	// Uses standard Kubernetes quantity notation (e.g. "20Gi").
	// +kubebuilder:default="10Gi"
	StorageSize string `json:"storageSize"`

	// StorageClassName is the StorageClass to use for PVCs.
	// If empty, the cluster's default StorageClass is used.
	// +optional
	StorageClassName *string `json:"storageClassName,omitempty"`

	// Backup configures scheduled pg_dump backups.
	// +optional
	Backup BackupSpec `json:"backup,omitempty"`

	// DatabaseName is the name of the default database created on first boot.
	// +kubebuilder:default="postgres"
	// +optional
	DatabaseName string `json:"databaseName,omitempty"`

	// Resources allows specifying resource requests/limits for the postgres container.
	// +optional
	Resources *ResourceRequirementsSpec `json:"resources,omitempty"`
}

// PostgreSQLStatus defines the observed state of a PostgreSQL cluster.
type PostgreSQLStatus struct {
	// Phase is the current lifecycle phase of the cluster.
	// +optional
	Phase Phase `json:"phase,omitempty"`

	// ReadyReplicas is the number of pods that have passed readiness checks.
	// +optional
	ReadyReplicas int32 `json:"readyReplicas,omitempty"`

	// CurrentVersion is the PostgreSQL version currently running.
	// Used to detect version change requests and initiate upgrade logic.
	// +optional
	CurrentVersion string `json:"currentVersion,omitempty"`

	// StatefulSetName holds the name of the managed StatefulSet.
	// +optional
	StatefulSetName string `json:"statefulSetName,omitempty"`

	// ServiceName holds the name of the ClusterIP service.
	// +optional
	ServiceName string `json:"serviceName,omitempty"`

	// HeadlessServiceName holds the name of the headless service used for pod DNS.
	// +optional
	HeadlessServiceName string `json:"headlessServiceName,omitempty"`

	// BackupCronJobName is set when backup is enabled.
	// +optional
	BackupCronJobName string `json:"backupCronJobName,omitempty"`

	// LastBackupTime records the last successful backup timestamp.
	// +optional
	LastBackupTime *metav1.Time `json:"lastBackupTime,omitempty"`

	// Conditions provides standard machine-readable status signals.
	// +listType=map
	// +listMapKey=type
	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// ObservedGeneration is the .metadata.generation that was last reconciled.
	// Allows detecting spec changes that haven't been acted on yet.
	// +optional
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
}

// Condition type constants.
const (
	ConditionTypeReady     = "Ready"
	ConditionTypeAvailable = "Available"
	ConditionTypeDegraded  = "Degraded"
	ConditionTypeUpgrading = "Upgrading"
)

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=pg;psql,categories=databases
// +kubebuilder:printcolumn:name="Version",type=string,JSONPath=`.spec.version`
// +kubebuilder:printcolumn:name="Replicas",type=integer,JSONPath=`.spec.replicas`
// +kubebuilder:printcolumn:name="Ready",type=integer,JSONPath=`.status.readyReplicas`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`

// PostgreSQL is the Schema for the postgresqls API.
type PostgreSQL struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   PostgreSQLSpec   `json:"spec,omitempty"`
	Status PostgreSQLStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// PostgreSQLList contains a list of PostgreSQL.
type PostgreSQLList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []PostgreSQL `json:"items"`
}

func init() {
	SchemeBuilder.Register(&PostgreSQL{}, &PostgreSQLList{})
}
