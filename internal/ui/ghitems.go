package ui

// Platshållare tills pull requests och ärenden är byggda.
type gitHubItems = gitHub

func newGitHubItems(e *env, projectID int64, pulls bool) *gitHubItems { return newGitHub(e, projectID) }
