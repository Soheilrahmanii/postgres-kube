package builders_test

import (
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	dbv1alpha1 "github.com/soheil/postgres-operator/api/v1alpha1"
	. "github.com/soheil/postgres-operator/internal/controller/builders"
)

// ─────────────────────────────────────────────────────────────────────────────
// Helpers
// ─────────────────────────────────────────────────────────────────────────────

func testPG(name string) *dbv1alpha1.PostgreSQL {
	sc := "standard"
	return &dbv1alpha1.PostgreSQL{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
		Spec: dbv1alpha1.PostgreSQLSpec{
			Replicas:         2,
			Version:          "16",
			StorageSize:      "20Gi",
			StorageClassName: &sc,
			DatabaseName:     "mydb",
			Backup: dbv1alpha1.BackupSpec{
				Enabled:         true,
				Schedule:        "0 2 * * *",
				StorageLocation: "s3://bucket/pg",
				RetentionDays:   14,
			},
			Resources: &dbv1alpha1.ResourceRequirementsSpec{
				RequestsCPU:    "250m",
				RequestsMemory: "256Mi",
				LimitsCPU:      "500m",
				LimitsMemory:   "512Mi",
			},
		},
	}
}

// ─────────────────────────────────────────────────────────────────────────────
// Label tests
// ─────────────────────────────────────────────────────────────────────────────

func TestCommonLabels_RequiredKeys(t *testing.T) {
	pg := testPG("mypg")
	labels := CommonLabels(pg)

	required := []string{
		"app.kubernetes.io/name",
		"app.kubernetes.io/instance",
		"app.kubernetes.io/managed-by",
		"app.kubernetes.io/version",
		"db.soheil.io/cluster",
	}
	for _, k := range required {
		if _, ok := labels[k]; !ok {
			t.Errorf("CommonLabels missing key %q", k)
		}
	}
}

func TestCommonLabels_Values(t *testing.T) {
	pg := testPG("mypg")
	labels := CommonLabels(pg)

	cases := map[string]string{
		"app.kubernetes.io/name":       "postgresql",
		"app.kubernetes.io/instance":   "mypg",
		"app.kubernetes.io/managed-by": "postgres-operator",
		"app.kubernetes.io/version":    "16",
		"db.soheil.io/cluster":         "mypg",
	}
	for k, want := range cases {
		if got := labels[k]; got != want {
			t.Errorf("CommonLabels[%q] = %q, want %q", k, got, want)
		}
	}
}

func TestSelectorLabels_IsSubsetOfCommon(t *testing.T) {
	pg := testPG("mypg")
	common := CommonLabels(pg)
	selector := SelectorLabels(pg)

	for k, v := range selector {
		if cv, ok := common[k]; !ok || cv != v {
			t.Errorf("SelectorLabels[%q]=%q is not in CommonLabels", k, v)
		}
	}
}

func TestSelectorLabels_ExcludesVersionLabel(t *testing.T) {
	pg := testPG("mypg")
	selector := SelectorLabels(pg)
	// Version must NOT be in the selector: changing version would break selection.
	if _, ok := selector["app.kubernetes.io/version"]; ok {
		t.Error("SelectorLabels must not include app.kubernetes.io/version")
	}
}

// ─────────────────────────────────────────────────────────────────────────────
// Service name tests
// ─────────────────────────────────────────────────────────────────────────────

func TestHeadlessServiceName(t *testing.T) {
	pg := testPG("mycluster")
	if got := HeadlessServiceName(pg); got != "mycluster-headless" {
		t.Errorf("HeadlessServiceName = %q, want %q", got, "mycluster-headless")
	}
}

func TestServiceName(t *testing.T) {
	pg := testPG("mycluster")
	if got := ServiceName(pg); got != "mycluster" {
		t.Errorf("ServiceName = %q, want %q", got, "mycluster")
	}
}

// ─────────────────────────────────────────────────────────────────────────────
// HeadlessService tests
// ─────────────────────────────────────────────────────────────────────────────

func TestHeadlessService_ClusterIPNone(t *testing.T) {
	pg := testPG("mycluster")
	svc := HeadlessService(pg)
	if svc.Spec.ClusterIP != "None" {
		t.Errorf("HeadlessService.ClusterIP = %q, want %q", svc.Spec.ClusterIP, "None")
	}
}

func TestHeadlessService_PublishNotReadyAddresses(t *testing.T) {
	pg := testPG("mycluster")
	svc := HeadlessService(pg)
	if !svc.Spec.PublishNotReadyAddresses {
		t.Error("HeadlessService.PublishNotReadyAddresses should be true")
	}
}

func TestHeadlessService_Port(t *testing.T) {
	pg := testPG("mycluster")
	svc := HeadlessService(pg)
	if len(svc.Spec.Ports) == 0 || svc.Spec.Ports[0].Port != 5432 {
		t.Errorf("HeadlessService port mismatch; ports=%v", svc.Spec.Ports)
	}
}

func TestHeadlessService_SelectorMatchesSelectorLabels(t *testing.T) {
	pg := testPG("mycluster")
	svc := HeadlessService(pg)
	selector := SelectorLabels(pg)
	for k, v := range selector {
		if sv, ok := svc.Spec.Selector[k]; !ok || sv != v {
			t.Errorf("HeadlessService selector missing or wrong for key %q", k)
		}
	}
}

// ─────────────────────────────────────────────────────────────────────────────
// ClientService tests
// ─────────────────────────────────────────────────────────────────────────────

func TestClientService_TypeClusterIP(t *testing.T) {
	pg := testPG("mycluster")
	svc := ClientService(pg)
	if svc.Spec.Type != corev1.ServiceTypeClusterIP {
		t.Errorf("ClientService.Type = %v, want ClusterIP", svc.Spec.Type)
	}
}

func TestClientService_NotHeadless(t *testing.T) {
	pg := testPG("mycluster")
	svc := ClientService(pg)
	if svc.Spec.ClusterIP == "None" {
		t.Error("ClientService must not be headless")
	}
}

func TestClientService_Port(t *testing.T) {
	pg := testPG("mycluster")
	svc := ClientService(pg)
	if len(svc.Spec.Ports) == 0 || svc.Spec.Ports[0].Port != 5432 {
		t.Errorf("ClientService port mismatch; ports=%v", svc.Spec.Ports)
	}
}

// ─────────────────────────────────────────────────────────────────────────────
// StatefulSet tests
// ─────────────────────────────────────────────────────────────────────────────

func TestStatefulSetName(t *testing.T) {
	pg := testPG("mycluster")
	if got := StatefulSetName(pg); got != "mycluster" {
		t.Errorf("StatefulSetName = %q, want %q", got, "mycluster")
	}
}

func TestSecretName(t *testing.T) {
	pg := testPG("mycluster")
	if got := SecretName(pg); got != "mycluster-postgres-secret" {
		t.Errorf("SecretName = %q, want %q", got, "mycluster-postgres-secret")
	}
}

func TestStatefulSet_Image(t *testing.T) {
	cases := []struct {
		version string
		want    string
	}{
		{"14", "postgres:14-alpine"},
		{"15", "postgres:15-alpine"},
		{"16", "postgres:16-alpine"},
	}
	for _, tc := range cases {
		pg := testPG("mycluster")
		pg.Spec.Version = tc.version
		sts, err := StatefulSet(pg)
		if err != nil {
			t.Fatalf("StatefulSet() error for version %s: %v", tc.version, err)
		}
		got := sts.Spec.Template.Spec.Containers[0].Image
		if got != tc.want {
			t.Errorf("version %s: image = %q, want %q", tc.version, got, tc.want)
		}
	}
}

func TestStatefulSet_ReplicaCount(t *testing.T) {
	pg := testPG("mycluster")
	pg.Spec.Replicas = 3
	sts, err := StatefulSet(pg)
	if err != nil {
		t.Fatal(err)
	}
	if sts.Spec.Replicas == nil || *sts.Spec.Replicas != 3 {
		t.Errorf("replicas = %v, want 3", sts.Spec.Replicas)
	}
}

func TestStatefulSet_ServiceName(t *testing.T) {
	pg := testPG("mycluster")
	sts, err := StatefulSet(pg)
	if err != nil {
		t.Fatal(err)
	}
	if sts.Spec.ServiceName != HeadlessServiceName(pg) {
		t.Errorf("StatefulSet.ServiceName = %q, want %q", sts.Spec.ServiceName, HeadlessServiceName(pg))
	}
}

func TestStatefulSet_VolumeClaimTemplate(t *testing.T) {
	pg := testPG("mycluster")
	sts, err := StatefulSet(pg)
	if err != nil {
		t.Fatal(err)
	}
	if len(sts.Spec.VolumeClaimTemplates) == 0 {
		t.Fatal("expected at least one VolumeClaimTemplate")
	}
	vct := sts.Spec.VolumeClaimTemplates[0]
	if vct.Name != DataVolumeName {
		t.Errorf("VCT name = %q, want %q", vct.Name, DataVolumeName)
	}
	storage := vct.Spec.Resources.Requests[corev1.ResourceStorage]
	if storage.String() != "20Gi" {
		t.Errorf("VCT storage = %q, want %q", storage.String(), "20Gi")
	}
}

func TestStatefulSet_StorageClassName(t *testing.T) {
	pg := testPG("mycluster")
	sts, err := StatefulSet(pg)
	if err != nil {
		t.Fatal(err)
	}
	vct := sts.Spec.VolumeClaimTemplates[0]
	if vct.Spec.StorageClassName == nil || *vct.Spec.StorageClassName != "standard" {
		t.Errorf("StorageClassName = %v, want standard", vct.Spec.StorageClassName)
	}
}

func TestStatefulSet_PGDATAEnv(t *testing.T) {
	pg := testPG("mycluster")
	sts, err := StatefulSet(pg)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range sts.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "PGDATA" {
			if e.Value != PGDataPath {
				t.Errorf("PGDATA = %q, want %q", e.Value, PGDataPath)
			}
			return
		}
	}
	t.Error("PGDATA env var not found in container spec")
}

func TestStatefulSet_PasswordFromSecret(t *testing.T) {
	pg := testPG("mycluster")
	sts, err := StatefulSet(pg)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range sts.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "POSTGRES_PASSWORD" {
			if e.ValueFrom == nil || e.ValueFrom.SecretKeyRef == nil {
				t.Error("POSTGRES_PASSWORD must reference a Secret")
			}
			if e.ValueFrom.SecretKeyRef.Name != SecretName(pg) {
				t.Errorf("SecretKeyRef.Name = %q, want %q", e.ValueFrom.SecretKeyRef.Name, SecretName(pg))
			}
			return
		}
	}
	t.Error("POSTGRES_PASSWORD env var not found")
}

func TestStatefulSet_ResourceRequirements(t *testing.T) {
	pg := testPG("mycluster")
	sts, err := StatefulSet(pg)
	if err != nil {
		t.Fatal(err)
	}
	reqs := sts.Spec.Template.Spec.Containers[0].Resources
	if reqs.Requests == nil {
		t.Fatal("expected non-nil resource requests")
	}
	if cpu := reqs.Requests[corev1.ResourceCPU]; cpu.String() != "250m" {
		t.Errorf("CPU request = %q, want 250m", cpu.String())
	}
	if mem := reqs.Requests[corev1.ResourceMemory]; mem.String() != "256Mi" {
		t.Errorf("memory request = %q, want 256Mi", mem.String())
	}
	if cpu := reqs.Limits[corev1.ResourceCPU]; cpu.String() != "500m" {
		t.Errorf("CPU limit = %q, want 500m", cpu.String())
	}
	if mem := reqs.Limits[corev1.ResourceMemory]; mem.String() != "512Mi" {
		t.Errorf("memory limit = %q, want 512Mi", mem.String())
	}
}

func TestStatefulSet_NoResourcesWhenNotSpecified(t *testing.T) {
	pg := testPG("mycluster")
	pg.Spec.Resources = nil
	sts, err := StatefulSet(pg)
	if err != nil {
		t.Fatal(err)
	}
	reqs := sts.Spec.Template.Spec.Containers[0].Resources
	if len(reqs.Requests) != 0 || len(reqs.Limits) != 0 {
		t.Error("expected empty resource requirements when spec.resources is nil")
	}
}

func TestStatefulSet_InvalidStorageSizeErrors(t *testing.T) {
	pg := testPG("mycluster")
	pg.Spec.StorageSize = "not-a-quantity"
	_, err := StatefulSet(pg)
	if err == nil {
		t.Error("expected error for invalid storage size, got nil")
	}
}

func TestStatefulSet_PodManagementPolicyParallel(t *testing.T) {
	pg := testPG("mycluster")
	sts, err := StatefulSet(pg)
	if err != nil {
		t.Fatal(err)
	}
	if sts.Spec.PodManagementPolicy != "Parallel" {
		t.Errorf("PodManagementPolicy = %q, want Parallel", sts.Spec.PodManagementPolicy)
	}
}

func TestStatefulSet_ReadinessProbeConfigured(t *testing.T) {
	pg := testPG("mycluster")
	sts, err := StatefulSet(pg)
	if err != nil {
		t.Fatal(err)
	}
	probe := sts.Spec.Template.Spec.Containers[0].ReadinessProbe
	if probe == nil || probe.Exec == nil {
		t.Error("expected readiness probe with exec handler")
	}
}

func TestStatefulSet_LivenessProbeConfigured(t *testing.T) {
	pg := testPG("mycluster")
	sts, err := StatefulSet(pg)
	if err != nil {
		t.Fatal(err)
	}
	probe := sts.Spec.Template.Spec.Containers[0].LivenessProbe
	if probe == nil || probe.Exec == nil {
		t.Error("expected liveness probe with exec handler")
	}
}

// ─────────────────────────────────────────────────────────────────────────────
// BackupCronJob tests
// ─────────────────────────────────────────────────────────────────────────────

func TestBackupCronJobName(t *testing.T) {
	pg := testPG("mycluster")
	if got := BackupCronJobName(pg); got != "mycluster-backup" {
		t.Errorf("BackupCronJobName = %q, want %q", got, "mycluster-backup")
	}
}

func TestBackupCronJob_Schedule(t *testing.T) {
	pg := testPG("mycluster")
	cj := BackupCronJob(pg)
	if cj.Spec.Schedule != "0 2 * * *" {
		t.Errorf("CronJob schedule = %q, want %q", cj.Spec.Schedule, "0 2 * * *")
	}
}

func TestBackupCronJob_ConcurrencyPolicyForbid(t *testing.T) {
	pg := testPG("mycluster")
	cj := BackupCronJob(pg)
	if cj.Spec.ConcurrencyPolicy != "Forbid" {
		t.Errorf("ConcurrencyPolicy = %q, want Forbid", cj.Spec.ConcurrencyPolicy)
	}
}

func TestBackupCronJob_RestartPolicyOnFailure(t *testing.T) {
	pg := testPG("mycluster")
	cj := BackupCronJob(pg)
	policy := cj.Spec.JobTemplate.Spec.Template.Spec.RestartPolicy
	if policy != corev1.RestartPolicyOnFailure {
		t.Errorf("RestartPolicy = %q, want OnFailure", policy)
	}
}

func TestBackupCronJob_UsesCorrectImage(t *testing.T) {
	pg := testPG("mycluster")
	cj := BackupCronJob(pg)
	containers := cj.Spec.JobTemplate.Spec.Template.Spec.Containers
	if len(containers) == 0 {
		t.Fatal("expected at least one container in backup CronJob")
	}
	if img := containers[0].Image; img != "postgres:16-alpine" {
		t.Errorf("backup container image = %q, want postgres:16-alpine", img)
	}
}

func TestBackupCronJob_PGPASSWORDFromSecret(t *testing.T) {
	pg := testPG("mycluster")
	cj := BackupCronJob(pg)
	for _, e := range cj.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "PGPASSWORD" {
			if e.ValueFrom == nil || e.ValueFrom.SecretKeyRef == nil {
				t.Error("PGPASSWORD must come from a SecretKeyRef")
			}
			if e.ValueFrom.SecretKeyRef.Name != SecretName(pg) {
				t.Errorf("PGPASSWORD SecretKeyRef.Name = %q, want %q",
					e.ValueFrom.SecretKeyRef.Name, SecretName(pg))
			}
			return
		}
	}
	t.Error("PGPASSWORD env var not found in backup container")
}

func TestBackupCronJob_ScriptContainsStorageLocation(t *testing.T) {
	pg := testPG("mycluster")
	cj := BackupCronJob(pg)
	args := cj.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Args
	if len(args) == 0 {
		t.Fatal("expected args in backup container")
	}
	if !strings.Contains(args[0], "s3://bucket/pg") {
		t.Errorf("backup script does not reference storage location; script=%s", args[0])
	}
}
