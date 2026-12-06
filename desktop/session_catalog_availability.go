package main

import (

)

type catalogWorkspaceAvailability struct {
	usable   bool
	complete bool
	ready    int
	pending  int
	failed   int
}

func (availability catalogWorkspaceAvailability) decorate(page ProjectTopicPage, revision uint64) ProjectTopicPage {
	page.Revision = max(page.Revision, revision)
	page.Complete = availability.complete
	page.ReadyDirectories = availability.ready
	page.PendingDirectories = availability.pending
	page.FailedDirectories = availability.failed
	return page
}




