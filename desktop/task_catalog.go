package main

import (

	"reasonix/internal/taskcatalog"
)

type TaskPageRequest struct {
	Scope      string   `json:"scope"`
	TabID      string   `json:"tabId"`
	ProjectKey string   `json:"projectKey"`
	States     []string `json:"states"`
	Query      string   `json:"query"`
	Cursor     string   `json:"cursor"`
	Limit      int      `json:"limit"`
}

type TaskCatalogItem = taskcatalog.Item
type TaskCatalogStatus = taskcatalog.Status

type TaskPage struct {
	Items       []TaskCatalogItem `json:"items"`
	NextCursor  string            `json:"nextCursor"`
	Revision    uint64            `json:"revision"`
	Partial     bool              `json:"partial"`
	StaleCursor bool              `json:"staleCursor"`
	Status      TaskCatalogStatus `json:"status"`
}

type TaskEventPageRequest struct {
	ProjectKey string `json:"projectKey"`
	TaskID     string `json:"taskId"`
	After      int    `json:"after"`
	Limit      int    `json:"limit"`
}

type TaskEventPage = taskcatalog.EventPage

type TaskActionRequest struct {
	ProjectKey      string `json:"projectKey"`
	TaskID          string `json:"taskId"`
	ExpectedVersion uint64 `json:"expectedVersion"`
	Reason          string `json:"reason"`
	IdempotencyKey  string `json:"idempotencyKey"`
}

type TaskOpenRequest struct {
	ProjectKey string `json:"projectKey"`
	TaskID     string `json:"taskId"`
}




























