package gitlabclient

import (
	"fmt"
	"iter"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// OAuthScopeReadUser is the scope requested on behalf of a visitor.
const OAuthScopeReadUser = "read_user"

// OAuthApplication is an OAuth application registered on the instance.
// Secret is only populated by CreateOAuthApplication for a confidential
// application.
type OAuthApplication struct {
	ClientID     string
	Secret       string
	Name         string
	CallbackURL  string
	ID           int64
	Confidential bool
}

// ListOAuthApplications iterates every OAuth application registered on the
// instance. It requires an instance-admin token.
func (c *WriteClient) ListOAuthApplications(options ...gitlab.RequestOptionFunc) iter.Seq2[*OAuthApplication, error] {
	pages := iteratePages(func(reqOpts ...gitlab.RequestOptionFunc) ([]*gitlab.Application, *gitlab.Response, error) {
		return c.raw.Applications.ListApplications(&gitlab.ListApplicationsOptions{}, withExtra(options, reqOpts...)...)
	})

	return func(yield func(*OAuthApplication, error) bool) {
		for app, err := range pages {
			if err != nil {
				yield(nil, fmt.Errorf("failed to list oauth applications: %w", err))

				return
			}

			if !yield(convertApplication(app), nil) {
				return
			}
		}
	}
}

// CreateOAuthApplication registers a new OAuth application on the instance.
// It requires an instance-admin token.
func (c *WriteClient) CreateOAuthApplication(name, redirectURI, scopes string, confidential bool, options ...gitlab.RequestOptionFunc) (*OAuthApplication, error) {
	app, _, err := c.raw.Applications.CreateApplication(&gitlab.CreateApplicationOptions{
		Name:         &name,
		RedirectURI:  &redirectURI,
		Scopes:       &scopes,
		Confidential: &confidential,
	}, options...)
	if err != nil {
		return nil, fmt.Errorf("failed to create oauth application %q: %w", name, err)
	}

	return convertApplication(app), nil
}

// convertApplication maps GitLab's representation onto this package's, so
// callers never handle the client library's types directly.
func convertApplication(app *gitlab.Application) *OAuthApplication {
	if app == nil {
		return nil
	}

	return &OAuthApplication{
		ClientID:     app.ApplicationID,
		Secret:       app.Secret,
		Name:         app.ApplicationName,
		CallbackURL:  app.CallbackURL,
		ID:           app.ID,
		Confidential: app.Confidential,
	}
}
