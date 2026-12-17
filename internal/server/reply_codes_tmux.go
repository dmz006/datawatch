package server

var (
	replyCopyModeEntered = newReplyCode("copy_mode_entered", "[%1$s] Copy mode entered", "id")
	replyPageUpSent      = newReplyCode("page_up_sent", "[%1$s] page-up", "id")
	replyPageDownSent    = newReplyCode("page_down_sent", "[%1$s] page-down", "id")
	replyKeySent         = newReplyCode("key_sent", "[%1$s] Key sent: %2$s", "id", "keys")
	replyKeySendFailed   = newReplyCode("key_send_failed", "Error sending key \"%1$s\": %2$s", "key", "detail")
)
