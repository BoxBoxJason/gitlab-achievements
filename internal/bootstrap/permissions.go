package bootstrap

import (
	"context"
	"errors"
	"fmt"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// readVerifier is the subset of gitlabclient.ReadClient permission
// verification needs.
type readVerifier interface {
	Authenticate(options ...gitlab.RequestOptionFunc) error
	GetGroup(gid any, opt *gitlab.GetGroupOptions, options ...gitlab.RequestOptionFunc) (*gitlab.Group, error)
}

// writeVerifier is the subset of gitlabclient.WriteClient permission
// verification needs.
type writeVerifier interface {
	CurrentUser(options ...gitlab.RequestOptionFunc) (*gitlab.User, error)
	GetNamespaceMember(gid any, userID int64, options ...gitlab.RequestOptionFunc) (*gitlab.GroupMember, error)
}

// verifyPermissions checks the tokens' access and resolves namespacePath to
// its namespace ID. The read token must authenticate and read the
// namespace; the write token must belong to an instance admin with at least
// Maintainer on the namespace. Every problem found is reported.
func verifyPermissions(ctx context.Context, read readVerifier, write writeVerifier, namespacePath string) (int64, error) {
	var errs []error

	err := read.Authenticate(gitlab.WithContext(ctx))
	if err != nil {
		errs = append(errs, fmt.Errorf("read token: %w", err))
	}

	namespace, err := read.GetGroup(namespacePath, nil, gitlab.WithContext(ctx))
	if err != nil {
		errs = append(errs, fmt.Errorf("read token: failed to read achievements namespace %q: %w", namespacePath, err))
	}

	writeUser, err := write.CurrentUser(gitlab.WithContext(ctx))
	if err != nil {
		errs = append(errs, fmt.Errorf("write token: %w", err))
	} else if !writeUser.IsAdmin {
		errs = append(errs, fmt.Errorf("write token: user %q is not an instance admin, required to manage webhooks across the instance", writeUser.Username))
	}

	if namespace != nil && writeUser != nil {
		member, memberErr := write.GetNamespaceMember(namespace.ID, writeUser.ID, gitlab.WithContext(ctx))
		if memberErr != nil {
			errs = append(errs, fmt.Errorf("write token: failed to verify role on namespace %q: %w", namespacePath, memberErr))
		} else if member.AccessLevel < gitlab.MaintainerPermissions {
			errs = append(errs, fmt.Errorf(
				"write token: user %q has access level %d on namespace %q, need at least Maintainer (%d)",
				writeUser.Username, member.AccessLevel, namespacePath, gitlab.MaintainerPermissions,
			))
		}
	}

	joined := errors.Join(errs...)
	if joined != nil {
		return 0, joined
	}

	return namespace.ID, nil
}
