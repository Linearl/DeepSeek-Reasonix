package main

import (
	"errors"
	"io"
	"net/http"

	"reasonix/internal/control"
	"reasonix/internal/provider"
	"reasonix/internal/servepool"
)

func servePoolAttachmentForRoot(root, relPath string) servepool.ProjectAttachmentResponse {
	attachment, err := control.OpenAttachmentInRoot(root, relPath)
	if err != nil {
		status, code := http.StatusNotFound, "attachment_not_found"
		if errors.Is(err, control.ErrImageAttachmentTooLarge) {
			status, code = http.StatusRequestEntityTooLarge, "attachment_too_large"
		}
		return servepool.ProjectAttachmentResponse{Status: status, Code: code, Error: err.Error()}
	}
	defer attachment.Close()
	data, err := io.ReadAll(io.LimitReader(attachment.File, provider.MaxImageAttachmentBytes+1))
	if err != nil {
		return servepool.ProjectAttachmentResponse{
			Status: http.StatusInternalServerError, Code: "attachment_read_failed", Error: err.Error(),
		}
	}
	if len(data) > provider.MaxImageAttachmentBytes {
		return servepool.ProjectAttachmentResponse{
			Status: http.StatusRequestEntityTooLarge, Code: "attachment_too_large", Error: control.ErrImageAttachmentTooLarge.Error(),
		}
	}
	return servepool.ProjectAttachmentResponse{
		Status:      http.StatusOK,
		ContentType: attachment.Mime,
		Disposition: control.AttachmentContentDisposition(attachment.Name),
		Name:        attachment.Name,
		ModTime:     attachment.ModTime,
		Body:        data,
	}
}
