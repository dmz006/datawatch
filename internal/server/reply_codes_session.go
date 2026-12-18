package server

var (
	replyNewUsage             = newReplyCode("new_usage", "Usage: new: <task>")
	replySessionStarted       = newReplyCode("session_started", "[%1$s][%2$s] Started: %3$s\nTmux: %4$s", "host", "id", "task", "tmux")
	replyNoActiveSessions     = newReplyCode("no_active_sessions", "No active sessions.")
	replyInputSent            = newReplyCode("input_sent", "[%1$s] Input sent.", "id")
	replySessionKilled        = newReplyCode("session_killed", "[%1$s] Killed.", "id")
	replySessionNotFoundShort = newReplyCode("session_not_found_short", "Session not found.")
)

func startedReply(host, id, task, tmux string) commandReply {
	return replySessionStarted.reply(host, id, task, tmux)
}
