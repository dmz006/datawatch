package server

var replyUpdateInstalling = newReplyCode("update_installing", "Downloading v%1$s… daemon will restart automatically.", "version")

func updateInstallingBody(version string) map[string]any {
	n := replyUpdateInstalling.notice(version)
	return map[string]any{"status": "installing", "version": version, "code": n.Code, "args": n.Args}
}

func updateFailedFrame(version, detail string) map[string]any {
	n := updateFailedNotice(detail)
	return map[string]any{"version": version, "phase": "failed", "code": n.Code, "args": n.Args}
}
