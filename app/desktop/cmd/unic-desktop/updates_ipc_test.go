package main

import (
	"runtime"
	"testing"

	"github.com/uniclipboard/unic/app/desktop/internal/appupdates"
	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
)

func TestDesktopUpdateIdentityForPortableOwner(t *testing.T) {
	previous := appupdates.PublicKey
	t.Cleanup(func() { appupdates.PublicKey = previous })
	appupdates.PublicKey = ""
	if host.UpdateIdentity(appupdates.PortableOwner) != nil {
		t.Fatal("portable build without a key is update eligible")
	}

	appupdates.PublicKey = "fixture-key"
	identity := host.UpdateIdentity(appupdates.PortableOwner)
	if (identity != nil) != (runtime.GOOS == "windows") {
		t.Fatalf("portable update identity = %+v on %s", identity, runtime.GOOS)
	}
}
