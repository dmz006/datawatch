// Package autonomous — the repo CI watch alert text.
//
// The alert text is the operator-facing line (and body) the action
// phase raises through the Coordinator's alert sink when a record has
// been unresolved (failing, hung or pending) since first_seen_at past
// alert_minutes, once per episode. The wording always names the
// Automaton watch — the internal record type must not leak into the
// text the operator reads.
package autonomous

import "github.com/dmz006/datawatch/internal/alerts"

func repoCIWatchAlertNotice(rec *RepoCIWatchRecord) alerts.Notice {
	return alerts.CodeCIWatchRunUnresolved.Notice(alerts.LevelWarn,
		rec.Repo, rec.RefKind, rec.RefName, rec.Workflow, rec.Status, rec.RunID, rec.Classification,
		rec.FirstSeenAt.UTC().Format("2006-01-02 15:04:05 UTC"), rec.RunURL)
}
