package desktopkit

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
)

type DialogProps = boardui.DialogProps

// Dialog uses the BoardUI settings shell and its native modal focus scope.
func (k Kit) Dialog(p DialogProps, body func()) {
	k.modalKit().Dialog(p, body)
}

type AlertSuppression struct {
	Label   string
	Checked *ui.Signal[bool]
}

type AlertField struct {
	Label       string
	Value       *ui.Signal[string]
	Placeholder string
}

type AlertDialogProps struct {
	Open                      *ui.Signal[bool]
	Title, Description        string
	ConfirmLabel, CancelLabel string
	Destructive               bool
	// KeepOpenOnConfirm lets the caller close the alert after asynchronous work.
	KeepOpenOnConfirm bool
	Suppression       *AlertSuppression
	Field             *AlertField
	ConfirmDisabled   bool
	BusyLabel, Error  string
	// The readers follow asynchronous state while the alert stays mounted.
	ReadBusyLabel       func() string
	ReadError           func() string
	ReadConfirmDisabled func() bool
	OnConfirm, OnCancel func()
}

// AlertDialog traps focus until dismissal. A busy alert refuses dismissal.
func (k Kit) AlertDialog(p AlertDialogProps, body func()) {
	if p.Open == nil {
		p.Open = ui.NewSignal(false)
	}
	busyLabel := p.ReadBusyLabel
	if busyLabel == nil {
		busyLabel = func() string { return p.BusyLabel }
	}
	busy := func() bool { return busyLabel() != "" }
	disableConfirm := p.ReadConfirmDisabled
	if disableConfirm == nil {
		disableConfirm = func() bool { return p.ConfirmDisabled }
	}
	errorText := p.ReadError
	if errorText == nil {
		errorText = func() string { return p.Error }
	}
	ui.Watch(p.Open.Get, func(on, wasOpen bool) {
		if !on && wasOpen && ui.Untrack(busy) {
			p.Open.Set(true)
		}
	})
	variant := "primary"
	if p.Destructive {
		variant = "danger"
	}
	native := k.modalKit()
	native.Dialog(boardui.DialogProps{Open: p.Open, Title: p.Title, Description: p.Description, Width: 480}, func() {
		if body != nil {
			ui.Column().Key("body").Style(s.Gap(8)).Children(body)
		}
		if opt := p.Suppression; opt != nil && opt.Checked != nil {
			k.Checkbox(opt.Checked, CheckboxProps{Label: opt.Label}).Key("suppression").Disabled(busy).
				Style(s.Disabled(s.Opacity(.5)))
		}
		var initial ui.Element
		if f := p.Field; f != nil && f.Value != nil {
			initial = native.Input(f.Value, boardui.InputProps{Label: f.Label, Placeholder: f.Placeholder, DisabledValue: busy}).Key("field")
		}
		ui.Show(func() bool { return errorText() != "" }, func() {
			text := boardui.Typography("body-regular")
			ui.Text(errorText).Key("error").Role(ui.RoleAlert).Style(s.Font(boardui.FontFamily), s.FontSize(text.Size),
				s.FontWeight(s.Weight(text.Weight)), s.FixedLineHeight(text.LineHeight), s.LetterSpacing(text.LetterSpacing),
				s.TextColor(k.Color("text-error-primary")))
		})
		ui.Row().Key("actions").Style(s.Justify(s.End), s.Gap(12)).Children(func() { alertDialogButtons(native, &p, busy, &busyLabel, &variant, &disableConfirm, &initial) })
		initial.AutoFocus()
	})
}

func alertDialogButtons(native boardui.Kit, p *AlertDialogProps, busy func() bool, busyLabel *func() string, variant *string, disableConfirm *func() bool, initial *ui.Element) {
	cancel := native.DressButtonLive(ui.ButtonBase().Key("cancel"), func() string { return p.CancelLabel }, func() boardui.ButtonProps {
		return boardui.ButtonProps{Variant: "secondary", Disabled: busy()}
	}).OnClick(func() {
		p.Open.Set(false)
		if p.OnCancel != nil {
			p.OnCancel()
		}
	})
	confirm := native.DressButtonLive(ui.ButtonBase().Key("confirm"), func() string {
		if label := (*busyLabel)(); label != "" {
			return label
		}
		return p.ConfirmLabel
	}, func() boardui.ButtonProps {
		return boardui.ButtonProps{Variant: (*variant), Disabled: (*disableConfirm)(), Busy: busy()}
	}).OnClick(func() {
		if !p.KeepOpenOnConfirm {
			p.Open.Set(false)
		}
		if p.OnConfirm != nil {
			p.OnConfirm()
		}
	})
	if !initial.Valid() {
		(*initial) = confirm
		if p.Destructive {
			(*initial) = cancel
		}
	}
}
