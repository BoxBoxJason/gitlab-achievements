package exclusion_test

import (
	"errors"
	"testing"

	"github.com/boxboxjason/gitlab-achievements/internal/db"
	"github.com/boxboxjason/gitlab-achievements/internal/exclusion"
)

func TestFilter_OptOutAndBackIn(t *testing.T) {
	t.Parallel()

	conn := openDB(t)
	filter := exclusion.NewFilter(conn, mustPolicy(t, true, nil, ""), nil, true)

	err := filter.OptOut(t.Context(), 21, "dana")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	standing, err := filter.Status(t.Context(), 21, "dana")
	if err != nil || standing.Reason != exclusion.OptedOut || standing.OptedOutAt == nil {
		t.Fatalf("expected dana to be opted out, got %q at %v (%v)", standing.Reason, standing.OptedOutAt, err)
	}

	checked, err := filter.Check(t.Context(), 21, "dana")
	if err != nil || checked != exclusion.OptedOut {
		t.Fatalf("expected activity from dana to be excluded, got %q (%v)", checked, err)
	}

	err = filter.OptIn(t.Context(), 21, "dana")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	standing, err = filter.Status(t.Context(), 21, "dana")
	if err != nil || standing.Reason != exclusion.Included || standing.OptedOutAt != nil {
		t.Fatalf("expected dana to take part again, got %q at %v (%v)", standing.Reason, standing.OptedOutAt, err)
	}
}

func TestFilter_OptOutDisabled(t *testing.T) {
	t.Parallel()

	conn := openDB(t)
	filter := exclusion.NewFilter(conn, mustPolicy(t, true, nil, ""), nil, false)

	err := filter.OptOut(t.Context(), 21, "dana")
	if !errors.Is(err, exclusion.ErrOptOutDisabled) {
		t.Fatalf("expected opt-out to be refused, got %v", err)
	}

	err = filter.OptIn(t.Context(), 21, "dana")
	if err != nil {
		t.Fatalf("expected opting back in to stay available, got %v", err)
	}
}

func TestFilter_OptInCreatesNobody(t *testing.T) {
	t.Parallel()

	conn := openDB(t)
	filter := exclusion.NewFilter(conn, mustPolicy(t, true, nil, ""), nil, true)

	err := filter.OptIn(t.Context(), 21, "dana")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var count int64

	err = conn.Model(&db.User{}).Count(&count).Error
	if err != nil || count != 0 {
		t.Fatalf("expected opting in an unseen user to record nothing, got %d rows (%v)", count, err)
	}
}

func TestFilter_StatusOfUnseenListedUser(t *testing.T) {
	t.Parallel()

	conn := openDB(t)
	filter := exclusion.NewFilter(conn, mustPolicy(t, true, []string{"renovate"}, ""), nil, true)

	standing, err := filter.Status(t.Context(), 21, "renovate")
	if err != nil || standing.Reason != exclusion.Configured || standing.OptedOutAt != nil {
		t.Fatalf("expected an unseen listed user to be reported excluded, got %q at %v (%v)", standing.Reason, standing.OptedOutAt, err)
	}
}
