package eventsapi

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
	"go.uber.org/zap"

	"github.com/boxboxjason/gitlab-achievements/internal/gitlabclient"
)

// maxInspectedCommits is how many of a push's newest commits are checked
// for authorship.
const maxInspectedCommits = 100

// emailTTL is how long a user's emails are cached.
const emailTTL = time.Hour

// EmailSource returns a user's email addresses, satisfied by
// *gitlabclient.WriteClient. On error, any addresses it returns are the
// ones it could read.
type EmailSource interface {
	UserEmails(ctx context.Context, gitlabUserID int64) ([]string, error)
}

// CommitSource lists a repository's newest commits, satisfied by
// *gitlabclient.ReadClient.
type CommitSource interface {
	NewestCommits(pid any, revision string, limit int64, options ...gitlab.RequestOptionFunc) ([]*gitlab.Commit, error)
}

// Push is one branch push.
type Push struct {
	// Before is the ref's previous SHA, empty or null for a new ref.
	Before string
	// After is the ref's new SHA, empty or null for a deleted ref.
	After string
	// AuthorEmails are the author emails of the push's commits, if known.
	// They are used only when they cover all Total commits.
	AuthorEmails []string
	ProjectID    int64
	// PusherID is the GitLab user the push is attributed to.
	PusherID int64
	// Total is how many commits the push delivered.
	Total int64
}

// Counter counts the commits of a push authored by its pusher, by matching
// commit author emails against the pusher's GitLab emails. It makes at most
// one commit request per push and caches each pusher's emails.
type Counter struct {
	emails  EmailSource
	commits CommitSource
	graphs  GraphSource
	now     func() time.Time
	cache   map[int64]cachedEmails
	mu      sync.Mutex
}

// CounterOption configures a Counter.
type CounterOption func(*Counter)

// WithCommitGraph lets the counters ForProject returns read a project's
// commits from source in one listing, once the project's pushes have cost
// as many commit requests as the listing is expected to.
func WithCommitGraph(source GraphSource) CounterOption {
	return func(c *Counter) {
		c.graphs = source
	}
}

// cachedEmails is a user's lowercased email set and when it was read.
type cachedEmails struct {
	readAt time.Time
	set    map[string]bool
}

// NewCounter builds a Counter reading emails and commits from the given
// sources.
func NewCounter(emails EmailSource, commits CommitSource, opts ...CounterOption) *Counter {
	counter := &Counter{
		emails:  emails,
		commits: commits,
		now:     time.Now,
		cache:   map[int64]cachedEmails{},
	}

	for _, opt := range opts {
		opt(counter)
	}

	return counter
}

// Authored returns how many of the push's commits have an author email
// belonging to the pusher. Only the push's newest maxInspectedCommits
// commits are checked. A pusher or commits GitLab no longer has count
// zero, as do commits the read token may not list. Emails the write token
// may not read are left out.
//
// Proof: AUTH-1 in _proofs/Proofs/Events/Authorship.lean.
func (c *Counter) Authored(ctx context.Context, push *Push) (int64, error) {
	return c.countAuthored(ctx, push, c.authorEmails)
}

// countAuthored is Authored with the push's author emails read by resolve.
func (c *Counter) countAuthored(ctx context.Context, push *Push, resolve func(context.Context, *Push) ([]string, error)) (int64, error) {
	if push.Total <= 0 || missingSHA(push.After) {
		return 0, nil
	}

	owned, err := c.pusherEmails(ctx, push.PusherID)
	if err != nil || len(owned) == 0 {
		return 0, err
	}

	authors, err := resolve(ctx, push)
	if err != nil {
		return 0, ignoreUnreadable(err)
	}

	var matched int64

	for _, email := range authors {
		if owned[normalizeEmail(email)] {
			matched++
		}
	}

	return min(matched, push.Total), nil
}

// authorEmails returns the author emails of the push's commits, from the
// push itself when complete, else from one commits request.
func (c *Counter) authorEmails(ctx context.Context, push *Push) ([]string, error) {
	if int64(len(push.AuthorEmails)) >= push.Total {
		return push.AuthorEmails, nil
	}

	revision := push.After
	if !missingSHA(push.Before) {
		revision = push.Before + ".." + push.After
	}

	commits, err := c.commits.NewestCommits(push.ProjectID, revision, min(push.Total, maxInspectedCommits), gitlab.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("failed to list the commits of a push to project %d: %w", push.ProjectID, err)
	}

	emails := make([]string, 0, len(commits))
	for _, commit := range commits {
		emails = append(emails, commit.AuthorEmail)
	}

	return emails, nil
}

// pusherEmails returns the pusher's lowercased email set, cached for
// emailTTL. When the emails are unreadable, the set holds those that were
// read.
func (c *Counter) pusherEmails(ctx context.Context, userID int64) (map[string]bool, error) {
	now := c.now()

	c.mu.Lock()
	cached, ok := c.cache[userID]
	c.mu.Unlock()

	if ok && now.Sub(cached.readAt) < emailTTL {
		return cached.set, nil
	}

	emails, err := c.emails.UserEmails(ctx, userID)
	if err != nil {
		err = fmt.Errorf("failed to read the emails of user %d: %w", userID, err)
		if !unreadable(err) {
			return nil, err
		}

		logUnreadable(err)
	}

	set := make(map[string]bool, len(emails))

	for _, email := range emails {
		if normalized := normalizeEmail(email); normalized != "" {
			set[normalized] = true
		}
	}

	c.mu.Lock()
	c.cache[userID] = cachedEmails{set: set, readAt: now}
	c.mu.Unlock()

	return set, nil
}

// unreadable reports whether err is a 400, 403 or 404, which retrying
// does not fix.
func unreadable(err error) bool {
	return gitlabclient.IsNotFound(err) ||
		gitlab.HasStatusCode(err, http.StatusBadRequest) ||
		gitlab.HasStatusCode(err, http.StatusForbidden)
}

// ignoreUnreadable returns nil for an unreadable error, logging those other
// than a 404, and err otherwise.
func ignoreUnreadable(err error) error {
	if !unreadable(err) {
		return err
	}

	logUnreadable(err)

	return nil
}

// logUnreadable logs an unreadable error other than a 404.
func logUnreadable(err error) {
	if !gitlabclient.IsNotFound(err) {
		zap.L().Warn("could not read commit authorship, some commits go uncredited", zap.Error(err))
	}
}

// normalizeEmail trims and lowercases an email address.
func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// missingSHA reports whether sha names no commit.
func missingSHA(sha string) bool {
	return sha == "" || sha == nullSHA
}
