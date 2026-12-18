package server

var (
	replyCopyModeFullScreen = newReplyCode("copy_mode_full_screen", "[%1$s] Full-screen app: Page Up / Page Down go to the app", "id")
	replyScrollNotActive    = newReplyCode("scroll_not_active", "[%1$s] not in scroll mode", "id")
	replyScrollModeLeft     = newReplyCode("scroll_mode_left", "[%1$s] scroll mode left", "id")
)
