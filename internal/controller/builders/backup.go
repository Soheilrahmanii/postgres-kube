package builders

import (
	"fmt"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	dbv1alpha1 "github.com/soheil/postgres-operator/api/v1alpha1"
)

// BackupCronJobName returns the canonical CronJob name for cluster backups.
func BackupCronJobName(pg *dbv1alpha1.PostgreSQL) string {
	return pg.Name + "-backup"
}

// BackupCronJob builds a CronJob that runs pg_dump and uploads the result to
// the configured StorageLocation. No real S3 credentials are required for the
// demo — the upload command is a placeholder that logs the path it would write to.
//
// Design notes:
//   - concurrencyPolicy: Forbid — prevents overlapping backup jobs.
//   - successfulJobsHistoryLimit: 3 — keeps the last 3 completed jobs visible.
//   - The backup pod connects to the headless service on pod-0 (primary convention).
//     In a real HA setup you'd point this at a read replica.
func BackupCronJob(pg *dbv1alpha1.PostgreSQL) *batchv1.CronJob {
	labels := CommonLabels(pg)
	successLimit := int32(3)
	failedLimit := int32(1)
	backoffLimit := int32(2)
	forbid := batchv1.ForbidConcurrent

	image := "postgres:" + pg.Spec.Version + "-alpine"
	host := fmt.Sprintf("%s-0.%s.%s.svc.cluster.local",
		StatefulSetName(pg), HeadlessServiceName(pg), pg.Namespace)

	// The backup script:
	//   1. Run pg_dump and write to a timestamped local file.
	//   2. "Upload" to the storage location (mocked — just echoes the path).
	//   3. Remove the local file.
	backupScript := fmt.Sprintf(`
set -e
TIMESTAMP=$(date +%%Y%%m%%d%%H%%M%%S)
BACKUP_FILE="/tmp/backup_${TIMESTAMP}.dump"
echo "Starting backup of %s on %s"
pg_dump \
  -h %s \
  -U postgres \
  -d %s \
  -Fc \
  --no-password \
  -f "${BACKUP_FILE}"
echo "Backup complete: ${BACKUP_FILE} ($(du -sh ${BACKUP_FILE} | cut -f1))"
echo "[MOCK] Uploading to %s/backup_${TIMESTAMP}.dump"
# In production: aws s3 cp "${BACKUP_FILE}" "%s/backup_${TIMESTAMP}.dump"
rm -f "${BACKUP_FILE}"
echo "Done."
`,
		pg.Spec.DatabaseName,
		host,
		host,
		pg.Spec.DatabaseName,
		pg.Spec.Backup.StorageLocation,
		pg.Spec.Backup.StorageLocation,
	)

	cj := &batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{
			Name:      BackupCronJobName(pg),
			Namespace: pg.Namespace,
			Labels:    labels,
		},
		Spec: batchv1.CronJobSpec{
			Schedule:                   pg.Spec.Backup.Schedule,
			ConcurrencyPolicy:          forbid,
			SuccessfulJobsHistoryLimit: &successLimit,
			FailedJobsHistoryLimit:     &failedLimit,
			JobTemplate: batchv1.JobTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labels,
				},
				Spec: batchv1.JobSpec{
					BackoffLimit: &backoffLimit,
					Template: corev1.PodTemplateSpec{
						ObjectMeta: metav1.ObjectMeta{
							Labels: labels,
						},
						Spec: corev1.PodSpec{
							RestartPolicy: corev1.RestartPolicyOnFailure,
							Containers: []corev1.Container{
								{
									Name:    "backup",
									Image:   image,
									Command: []string{"/bin/sh", "-c"},
									Args:    []string{backupScript},
									Env: []corev1.EnvVar{
										{
											Name: "PGPASSWORD",
											ValueFrom: &corev1.EnvVarSource{
												SecretKeyRef: &corev1.SecretKeySelector{
													LocalObjectReference: corev1.LocalObjectReference{
														Name: SecretName(pg),
													},
													Key: "password",
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}

	return cj
}
