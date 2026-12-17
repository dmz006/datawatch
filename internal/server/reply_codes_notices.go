package server

var (
	replyPeerLacksCapability       = newReplyCode("peer_lacks_capability", "federation peer lacks capability: %1$s", "capability")
	replyEbpfCapMissing            = newReplyCode("ebpf_cap_missing", "Warning: eBPF enabled but CAP_BPF missing (a release replaces the binary file and removes its capabilities). Restart will start without eBPF. Run: datawatch setup ebpf — then restart again. %1$s", "binary")
	replyDaemonRestarting          = newReplyCode("daemon_restarting", "Daemon restarting…")
	replyUpdateDownloading         = newReplyCode("update_downloading", "[update] Downloading v%1$s…", "version")
	replyUpdateFailed              = newReplyCode("update_failed", "[update] Install failed: %1$s", "detail")
	replyUpdateInstalledRestarting = newReplyCode("update_installed_restarting", "[update] Installed v%1$s. Daemon restarting…", "version")
	replyUpdateRestartDeferred     = newReplyCode("update_restart_deferred", "[update] Installed v%1$s. Restart deferred: running work would be interrupted. Restart with force to apply.", "version")
)

func ebpfNotice(binary string) NotificationData { return replyEbpfCapMissing.notice(binary) }

func restartingNotice() NotificationData { return replyDaemonRestarting.notice() }

func updateDownloadingNotice(version string) NotificationData {
	return replyUpdateDownloading.notice(version)
}

func updateFailedNotice(detail string) NotificationData { return replyUpdateFailed.notice(detail) }

func updateInstalledNotice(version string) NotificationData {
	return replyUpdateInstalledRestarting.notice(version)
}

func updateDeferredNotice(version string) NotificationData {
	return replyUpdateRestartDeferred.notice(version)
}
