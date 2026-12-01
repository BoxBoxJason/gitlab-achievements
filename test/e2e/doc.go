// Package e2e runs the built binary against a real, throwaway GitLab
// instance and checks that every catalog criteria advances through the
// webhook path and the backfill and reconcile paths.
//
// It is behind the e2e build tag and skips unless pointed at an instance.
// See test/e2e/run.sh and docs/content/docs/e2e.md.
package e2e
