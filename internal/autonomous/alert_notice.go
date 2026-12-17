package autonomous

import "github.com/dmz006/datawatch/internal/alerts"

func wordNotice(level, title, body string) alerts.Notice {
	return alerts.ExternalNotice(alerts.ParseLevel(level), title, body)
}
