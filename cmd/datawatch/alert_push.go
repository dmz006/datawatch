package main

import (
	alertspkg "github.com/dmz006/datawatch/internal/alerts"
	apnspkg "github.com/dmz006/datawatch/internal/apns"
)

func apnsAlertPayload(a *alertspkg.Alert) *apnspkg.AlertPayload {
	title, body := a.Text()
	return &apnspkg.AlertPayload{Title: title, Body: body}
}
