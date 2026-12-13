package reconcile

import (
	"net/http"
	"testing"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

func TestRun_RetriesAnUnreadableProjectFromWhereItStopped(t *testing.T) {
	t.Parallel()

	conn := testConn(t)
	read := oneProjectInstance()
	read.eventsErr = map[int64]error{1: statusErr(http.StatusForbidden)}
	now := startedAt

	pass := func() {
		t.Helper()

		_, err := Run(t.Context(), read, conn, &recorder{}, Options{
			Lookback: 48 * time.Hour,
			Now:      func() time.Time { return now },
		})
		if err != nil {
			t.Fatalf("expected no error, got: %v", err)
		}
	}

	pass()

	first := time.Time(*read.eventsOpt[1].After)

	// Ten days later the project is readable and no longer listed as active.
	now = startedAt.AddDate(0, 0, 10)
	read.eventsErr = nil
	read.projects = []*gitlab.Project{}
	read.eventsOpt = nil

	pass()

	after := read.eventsOpt[1].After
	if after == nil || !time.Time(*after).Equal(first) {
		t.Fatalf("expected the retry to read from %s, got %v", first, after)
	}

	owed, err := loadUnread(conn)
	if err != nil || len(owed) != 0 {
		t.Errorf("expected nothing left unread, got %v (%v)", owed, err)
	}
}
