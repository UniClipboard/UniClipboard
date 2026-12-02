package serviceautostart

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"
)

const windowsTaskOwner = "UniClipboard unicd login"

type windowsTaskXML struct {
	RegistrationInfo struct {
		Source string `xml:"Source"`
	} `xml:"RegistrationInfo"`
	Triggers struct {
		Items []windowsRawElement `xml:",any"`
	} `xml:"Triggers"`
	Actions struct {
		Items []windowsRawElement `xml:",any"`
	} `xml:"Actions"`
}

type windowsRawElement struct {
	XMLName xml.Name
	Inner   []byte `xml:",innerxml"`
}

type windowsExecActionXML struct {
	Command   string `xml:"Command"`
	Arguments string `xml:"Arguments"`
}

type windowsLogonTriggerXML struct {
	Enabled *bool `xml:"Enabled"`
}

// parseWindowsTaskXML validates ownership and extracts registration state from
// the Task Scheduler 2.0 XML returned by IRegisteredTask::get_Xml.
func parseWindowsTaskXML(xmlText string, taskEnabled bool, expectedArgs string) (Registration, error) {
	dec := xml.NewDecoder(strings.NewReader(xmlText))
	// IRegisteredTask::get_Xml emits encoding="UTF-16" in its XML declaration,
	// even after the BSTR has been converted to a UTF-8 Go string.
	dec.CharsetReader = func(_ string, input io.Reader) (io.Reader, error) {
		return input, nil
	}
	var task windowsTaskXML
	if err := dec.Decode(&task); err != nil {
		return Registration{}, fmt.Errorf("read Windows login task XML: %w", err)
	}
	if task.RegistrationInfo.Source != windowsTaskOwner || len(task.Actions.Items) != 1 || task.Actions.Items[0].XMLName.Local != "Exec" {
		return Registration{}, errors.New("refusing to manage a task not created for this profile")
	}
	var execAction windowsExecActionXML
	if err := decodeInnerXML(task.Actions.Items[0].Inner, &execAction); err != nil {
		return Registration{}, fmt.Errorf("read Windows login task action: %w", err)
	}
	if execAction.Arguments != expectedArgs {
		return Registration{}, errors.New("refusing to manage a task not created for this profile")
	}

	triggerEnabled := false
	if len(task.Triggers.Items) == 1 && task.Triggers.Items[0].XMLName.Local == "LogonTrigger" {
		var logon windowsLogonTriggerXML
		if err := decodeInnerXML(task.Triggers.Items[0].Inner, &logon); err != nil {
			return Registration{}, fmt.Errorf("read Windows login task trigger: %w", err)
		}
		// In Task Scheduler 2.0 XML, <Enabled> defaults to true when omitted.
		triggerEnabled = logon.Enabled == nil || *logon.Enabled
	}

	return Registration{
		Registered: true,
		Enabled:    taskEnabled && triggerEnabled,
		Target:     execAction.Command,
	}, nil
}

func decodeInnerXML(inner []byte, dst any) error {
	wrapped := "<root>" + string(inner) + "</root>"
	return xml.Unmarshal([]byte(wrapped), dst)
}
