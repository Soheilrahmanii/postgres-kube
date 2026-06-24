package builders

import (
	dbv1alpha1 "github.com/soheil/postgres-operator/api/v1alpha1"
)

// CommonLabels returns the label set applied to all resources owned by a PostgreSQL CR.
// These labels are used both for ownership tracking and for Service selectors.
func CommonLabels(pg *dbv1alpha1.PostgreSQL) map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":       "postgresql",
		"app.kubernetes.io/instance":   pg.Name,
		"app.kubernetes.io/managed-by": "postgres-operator",
		"app.kubernetes.io/version":    pg.Spec.Version,
		"db.soheil.io/cluster":         pg.Name,
	}
}

// SelectorLabels is the minimal set used in Service and StatefulSet pod selectors.
// Deliberately excludes mutable fields (version) so a version upgrade doesn't break selection.
func SelectorLabels(pg *dbv1alpha1.PostgreSQL) map[string]string {
	return map[string]string{
		"app.kubernetes.io/name":     "postgresql",
		"app.kubernetes.io/instance": pg.Name,
		"db.soheil.io/cluster":       pg.Name,
	}
}
