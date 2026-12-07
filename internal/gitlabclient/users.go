package gitlabclient

import (
	"context"
	"fmt"
	"iter"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// GetUser retrieves a single user by ID.
func (c *ReadClient) GetUser(user int64, opt *gitlab.GetUserOptions, options ...gitlab.RequestOptionFunc) (*gitlab.User, error) {
	u, _, err := c.raw.Users.GetUser(user, opt, options...)
	if err != nil {
		return nil, fmt.Errorf("failed to get user: %w", err)
	}

	return u, nil
}

// Authenticate checks that GitLab accepts the read token by retrieving the
// user it authenticates as.
func (c *ReadClient) Authenticate(options ...gitlab.RequestOptionFunc) error {
	_, _, err := c.raw.Users.CurrentUser(options...)
	if err != nil {
		return fmt.Errorf("failed to get current user: %w", err)
	}

	return nil
}

// CurrentUser retrieves the user identity the write token authenticates as.
func (c *WriteClient) CurrentUser(options ...gitlab.RequestOptionFunc) (*gitlab.User, error) {
	u, _, err := c.raw.Users.CurrentUser(options...)
	if err != nil {
		return nil, fmt.Errorf("failed to get current user: %w", err)
	}

	return u, nil
}

// ListUsers iterates every user matching opt.
func (c *ReadClient) ListUsers(opt *gitlab.ListUsersOptions, options ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.User, error] {
	return iteratePages(func(reqOpts ...gitlab.RequestOptionFunc) ([]*gitlab.User, *gitlab.Response, error) {
		return c.raw.Users.ListUsers(opt, withExtra(options, reqOpts...)...)
	})
}

// IsBot reports whether GitLab flags the account as a bot.
func (c *ReadClient) IsBot(ctx context.Context, gitlabUserID int64) (bool, error) {
	user, err := c.GetUser(gitlabUserID, nil, gitlab.WithContext(ctx))
	if err != nil {
		return false, err
	}

	return user.Bot, nil
}

// UserEmails returns the user's primary, commit, public and confirmed
// secondary email addresses. Private addresses require an instance-admin
// token.
func (c *WriteClient) UserEmails(ctx context.Context, gitlabUserID int64) ([]string, error) {
	user, _, err := c.raw.Users.GetUser(gitlabUserID, nil, gitlab.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("failed to get user: %w", err)
	}

	emails := []string{user.Email, user.CommitEmail, user.PublicEmail}

	secondary, _, err := c.raw.Users.ListEmailsForUser(gitlabUserID, &gitlab.ListEmailsForUserOptions{
		ListOptions: gitlab.ListOptions{PerPage: maxPerPage},
	}, gitlab.WithContext(ctx))
	if err != nil {
		return nil, fmt.Errorf("failed to list user emails: %w", err)
	}

	for _, email := range secondary {
		if email.ConfirmedAt != nil {
			emails = append(emails, email.Email)
		}
	}

	return emails, nil
}
