package bootstrap

import (
	"iter"

	gitlab "gitlab.com/gitlab-org/api/client-go/v3"
)

// fakeTargetLister serves a canned instance layout to the sweep.
type fakeTargetLister struct {
	projectsOpt gitlab.ListProjectsOptions
	groupsOpt   gitlab.ListGroupsOptions
	groupsErr   error
	projectsErr error
	groups      []*gitlab.Group
	projects    []*gitlab.Project
}

func (f *fakeTargetLister) ListGroups(opt *gitlab.ListGroupsOptions, _ ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Group, error] {
	f.groupsOpt = *opt

	return func(yield func(*gitlab.Group, error) bool) {
		if f.groupsErr != nil {
			yield(nil, f.groupsErr)

			return
		}

		for _, group := range f.groups {
			if !yield(group, nil) {
				return
			}
		}
	}
}

func (f *fakeTargetLister) ListProjects(opt *gitlab.ListProjectsOptions, _ ...gitlab.RequestOptionFunc) iter.Seq2[*gitlab.Project, error] {
	f.projectsOpt = *opt

	return func(yield func(*gitlab.Project, error) bool) {
		if f.projectsErr != nil {
			yield(nil, f.projectsErr)

			return
		}

		for _, project := range f.projects {
			if !yield(project, nil) {
				return
			}
		}
	}
}

// groupProject builds a project the sweep covers: one owned by a group.
// Projects in personal namespaces are out of scope on every tier.
func groupProject(id int64) *gitlab.Project {
	return &gitlab.Project{
		ID:        id,
		Namespace: &gitlab.ProjectNamespace{ID: 900 + id, Kind: "group"},
	}
}

// userProject builds a project in a personal namespace, which the sweep
// skips.
func userProject(id int64) *gitlab.Project {
	return &gitlab.Project{
		ID:        id,
		Namespace: &gitlab.ProjectNamespace{ID: 900 + id, Kind: "user"},
	}
}

// twoGroupInstance is a minimal instance: two top-level groups and three
// group-owned projects spread across them.
func twoGroupInstance() *fakeTargetLister {
	return &fakeTargetLister{
		groups:   []*gitlab.Group{{ID: 1}, {ID: 2}},
		projects: []*gitlab.Project{groupProject(10), groupProject(11), groupProject(20)},
	}
}

// asInt64 returns id when it is an int64, and 0 otherwise.
func asInt64(id any) int64 {
	if value, ok := id.(int64); ok {
		return value
	}

	return 0
}
