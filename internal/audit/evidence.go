package audit

const (
	StepUseApplyRequested   StepType = "use.apply_requested"
	StepUseApplyFailed      StepType = "use.apply_failed"
	StepUseApplyDeferred    StepType = "use.apply_deferred"
	StepUseApplyInvalidated StepType = "use.apply_invalidated"
	StepHistoryCleanup      StepType = "history.cleanup"
	StepDeviceTrusted       StepType = "trust.device_trusted"
	StepDeviceApproved      StepType = "trust.device_approved"
	StepDeviceRevoked       StepType = "trust.device_revoked"
	StepBindingAuthorized   StepType = "trust.binding_authorized"
	StepBindingUpdated      StepType = "trust.binding_updated"
	StepBindingRemoved      StepType = "trust.binding_removed"
	StepChannelAdded        StepType = "channel.added"
	StepChannelUpdated      StepType = "channel.updated"
	StepChannelEnabled      StepType = "channel.enabled"
	StepChannelDisabled     StepType = "channel.disabled"
	StepChannelAutoApplyOn  StepType = "channel.auto_apply_enabled"
	StepChannelAutoApplyOff StepType = "channel.auto_apply_disabled"
	StepChannelRemoved      StepType = "channel.removed"
)
