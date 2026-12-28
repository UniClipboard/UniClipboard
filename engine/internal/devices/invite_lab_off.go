//go:build !unic_e2e

package devices

import "context"

// Normal builds have no fixture state, filesystem checks or fault controls.
type inviteLab struct{}

func (*Service) ConfigureInviteLab(string)                {}
func (inviteLab) record(string)                           {}
func (inviteLab) checkpoint(context.Context, string) bool { return true }
func (inviteLab) drop(string, int) bool                   { return false }

func (inviteLab) duplicate() bool { return false }
func (inviteLab) enabled() bool   { return false }

func (inviteLab) cutEcho() bool { return false }

func (inviteLab) cutBeforeVote() bool { return false }
