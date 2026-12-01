package gitlabclient

import (
	"fmt"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// GetLicense retrieves the instance's license. It requires an instance-admin
// token. Instances without a license answer 404.
func (c *WriteClient) GetLicense(options ...gitlab.RequestOptionFunc) (*gitlab.License, error) {
	license, _, err := c.raw.License.GetLicense(options...)
	if err != nil {
		return nil, fmt.Errorf("failed to get instance license: %w", err)
	}

	return license, nil
}
