// Package workarea answers where a piece of work is: project, repository, branch and folder.
package workarea

import "context"

const MachineLocal = "local"

// Place is a folder on a machine; a path alone does not say where work is.
type Place struct {
	Machine, Path string
}

// Owner is a level and an id. The level is text so that its words are listed in one place only.
type Owner struct {
	Level, ID string
}

type Area struct {
	Owner                 Owner
	Project, Repo, Branch string
	Place                 Place
}

// Areas is for core code only; surfaces and plugins reach work through operations.
type Areas interface {
	ForProject(ctx context.Context, project string) (Area, error)
	ForTask(ctx context.Context, prdID, taskID string) (Area, error)
	ProjectOf(ctx context.Context, place Place) (project string, found bool)
}
