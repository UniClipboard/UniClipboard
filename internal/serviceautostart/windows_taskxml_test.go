package serviceautostart

import "testing"

func TestParseWindowsTaskXMLValidEnabled(t *testing.T) {
	xmlText := `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Source>UniClipboard unicd login</Source>
    <Description>UniClipboard background service</Description>
  </RegistrationInfo>
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>
      <UserId>S-1-5-21-1000</UserId>
    </LogonTrigger>
  </Triggers>
  <Actions Context="Author">
    <Exec>
      <Command>C:\Program Files\UniClipboard\unicd.exe</Command>
      <Arguments>--login C:\Users\mark\AppData\Roaming\unic</Arguments>
    </Exec>
  </Actions>
</Task>`

	reg, err := parseWindowsTaskXML(xmlText, true, `--login C:\Users\mark\AppData\Roaming\unic`)
	if err != nil {
		t.Fatalf("parseWindowsTaskXML returned error: %v", err)
	}
	if !reg.Registered || !reg.Enabled || reg.Target != `C:\Program Files\UniClipboard\unicd.exe` {
		t.Fatalf("unexpected registration: %+v", reg)
	}
}

func TestParseWindowsTaskXMLDefaultLogonTriggerEnabled(t *testing.T) {
	xmlText := `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Source>UniClipboard unicd login</Source>
  </RegistrationInfo>
  <Triggers>
    <LogonTrigger>
      <UserId>S-1-5-21-1000</UserId>
    </LogonTrigger>
  </Triggers>
  <Actions Context="Author">
    <Exec>
      <Command>C:\unicd.exe</Command>
      <Arguments>--login C:\unic</Arguments>
    </Exec>
  </Actions>
</Task>`

	reg, err := parseWindowsTaskXML(xmlText, true, `--login C:\unic`)
	if err != nil {
		t.Fatalf("parseWindowsTaskXML returned error: %v", err)
	}
	if !reg.Registered || !reg.Enabled {
		t.Fatalf("expected enabled registration when trigger Enabled omitted, got %+v", reg)
	}
}

func TestParseWindowsTaskXMLDisabledCases(t *testing.T) {
	base := `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo><Source>UniClipboard unicd login</Source></RegistrationInfo>
  <Triggers>%s</Triggers>
  <Actions Context="Author"><Exec><Command>C:\unicd.exe</Command><Arguments>--login C:\unic</Arguments></Exec></Actions>
</Task>`

	cases := []struct {
		name        string
		triggers    string
		taskEnabled bool
	}{
		{
			name:        "task disabled",
			triggers:    `<LogonTrigger><Enabled>true</Enabled></LogonTrigger>`,
			taskEnabled: false,
		},
		{
			name:        "trigger disabled",
			triggers:    `<LogonTrigger><Enabled>false</Enabled></LogonTrigger>`,
			taskEnabled: true,
		},
		{
			name:        "wrong trigger type",
			triggers:    `<BootTrigger><Enabled>true</Enabled></BootTrigger>`,
			taskEnabled: true,
		},
		{
			name:        "multiple triggers",
			triggers:    `<LogonTrigger><Enabled>true</Enabled></LogonTrigger><BootTrigger><Enabled>true</Enabled></BootTrigger>`,
			taskEnabled: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			xmlText := sprintf(base, tc.triggers)
			reg, err := parseWindowsTaskXML(xmlText, tc.taskEnabled, `--login C:\unic`)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reg.Registered || reg.Enabled {
				t.Fatalf("expected registered=true enabled=false, got %+v", reg)
			}
		})
	}
}

func TestParseWindowsTaskXMLRejectsForeignOwnership(t *testing.T) {
	cases := []struct {
		name string
		xml  string
	}{
		{
			name: "wrong source",
			xml:  `<Task><RegistrationInfo><Source>Other</Source></RegistrationInfo><Actions><Exec><Command>C:\unicd.exe</Command><Arguments>--login C:\unic</Arguments></Exec></Actions></Task>`,
		},
		{
			name: "wrong arguments",
			xml:  `<Task><RegistrationInfo><Source>UniClipboard unicd login</Source></RegistrationInfo><Actions><Exec><Command>C:\unicd.exe</Command><Arguments>--login C:\different</Arguments></Exec></Actions></Task>`,
		},
		{
			name: "multiple actions",
			xml:  `<Task><RegistrationInfo><Source>UniClipboard unicd login</Source></RegistrationInfo><Actions><Exec><Command>C:\unicd.exe</Command><Arguments>--login C:\unic</Arguments></Exec><Exec><Command>C:\other.exe</Command></Exec></Actions></Task>`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseWindowsTaskXML(tc.xml, true, `--login C:\unic`); err == nil {
				t.Fatalf("expected ownership rejection error for %s", tc.name)
			}
		})
	}
}

func sprintf(format, arg string) string {
	for i := 0; i+1 < len(format); i++ {
		if format[i] == '%' && format[i+1] == 's' {
			return format[:i] + arg + format[i+2:]
		}
	}
	return format
}
