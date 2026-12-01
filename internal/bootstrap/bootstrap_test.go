package bootstrap

import (
	"errors"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"

	"github.com/boxboxjason/gitlab-achievements/internal/config"
	appdb "github.com/boxboxjason/gitlab-achievements/internal/db"
)

type fakeWriteAll struct {
	fakeWriteVerifier
	fakeHookManager
	fakeAchievementWriter
}

// fakeReadAll is what bootstrap reads, plus the group and project
// enumeration the hook sweep walks, so a test can tell Run left the sweep
// alone rather than merely lacked the means to run it.
type fakeReadAll struct {
	fakeReadVerifier
	fakeTargetLister
}

func validReadAll() *fakeReadAll {
	return &fakeReadAll{
		fakeReadVerifier: *validReadVerifier(),
		fakeTargetLister: fakeTargetLister{
			groups:   []*gitlab.Group{{ID: 1}},
			projects: []*gitlab.Project{groupProject(10)},
		},
	}
}

func testCfg() *config.Config {
	return &config.Config{
		AchievementsNamespace: "achievements",
		WebhookSecret:         "s3cr3t",
		HookScope:             string(config.HookScopeProject),
	}
}

func TestRun_Success(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	writeAll := &fakeWriteAll{
		fakeWriteVerifier: *validWriteVerifier(),
	}

	clients := Client{
		Read:  validReadAll(),
		Write: writeAll,
	}

	report, err := Run(t.Context(), clients, conn, testCfg())
	if err != nil {
		t.Fatalf("expected no error, got: %v", err)
	}

	if report.NamespaceID != 42 {
		t.Errorf("expected namespace id 42, got %d", report.NamespaceID)
	}

	if report.Achievements.Created == 0 {
		t.Errorf("expected at least one achievement to be created, got %+v", report.Achievements)
	}

	// The sweep is the server's background job (see ReconcileWebhooks):
	// on a large instance it takes long enough that running it here would
	// hold startup back for it.
	if writeAll.addCalls != 0 {
		t.Errorf("expected bootstrap to leave webhook registration to the background sweep, got %d calls", writeAll.addCalls)
	}
}

func TestRun_StopsAtPermissionFailure(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	badWrite := validWriteVerifier()
	badWrite.currentUserErr = errors.New("401 unauthorized")

	writeAll := &fakeWriteAll{fakeWriteVerifier: *badWrite}

	clients := Client{
		Read:  validReadAll(),
		Write: writeAll,
	}

	_, err := Run(t.Context(), clients, conn, testCfg())
	if err == nil {
		t.Fatal("expected an error, got nil")
	}

	var count int64
	conn.Model(&appdb.AchievementDefinition{}).Count(&count)

	if count != 0 {
		t.Errorf("expected no achievements to be created after a permission failure, got %d", count)
	}
}

func TestRun_StopsAtAchievementFailure(t *testing.T) {
	t.Parallel()

	conn := testConn(t)

	writeAll := &fakeWriteAll{
		fakeWriteVerifier:     *validWriteVerifier(),
		fakeAchievementWriter: fakeAchievementWriter{createErr: errors.New("permission denied")},
	}

	clients := Client{
		Read:  validReadAll(),
		Write: writeAll,
	}

	_, err := Run(t.Context(), clients, conn, testCfg())
	if err == nil {
		t.Fatal("expected an error, got nil")
	}
}
