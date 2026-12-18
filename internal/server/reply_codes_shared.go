package server

var (
	replyUnknownCommand  = newReplyCode("unknown_command", "Unknown command. Send 'help' for available commands.")
	replySessionNotFound = newReplyCode("session_not_found", "Session %1$s not found", "id")
	replyCommandError    = newFailedReplyCode("command_error", "Error: %1$s", "detail")
	replyCommandOutput   = newReplyCode("command_output", "%1$s", "text")
)
