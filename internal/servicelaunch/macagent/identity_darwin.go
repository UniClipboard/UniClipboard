//go:build darwin && !ios

// Package macagent activates the signed, on-demand user agent in a Desktop
// installation. The existing local service socket owns all business traffic.
package macagent

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"

	paths "github.com/uniclipboard/unic/internal/localpaths"
)

var loadFoundation = sync.OnceValue(func() error {
	_, err := purego.Dlopen("/System/Library/Frameworks/Foundation.framework/Foundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	return err
})

type installation struct {
	bin, label, directory string
}

func (i installation) profileKey() string {
	digest := sha256.Sum256([]byte(i.bin + "\x00" + i.directory))
	return hex.EncodeToString(digest[:])
}

// A static job name serves one canonical desktop profile. Custom homes,
// sockets and unbundled CLI programs keep their independent lifecycle.
func locate(executable string) (installation, error) {
	bin := filepath.Dir(executable)
	contents := filepath.Dir(bin)
	app := filepath.Dir(contents)
	if filepath.Base(bin) != "MacOS" || filepath.Base(contents) != "Contents" || filepath.Ext(app) != ".app" {
		return installation{}, nil
	}
	agents := filepath.Join(contents, "Library", "LaunchAgents")
	if _, err := os.Stat(agents); errors.Is(err, os.ErrNotExist) {
		return installation{}, nil
	} else if err != nil {
		return installation{}, err
	}
	dir, err := paths.DefaultDir()
	if err != nil {
		return installation{}, err
	}
	// A custom profile may be the first and only profile on the machine.
	if resolved, resolveErr := paths.EvalSymlinks(dir); resolveErr == nil {
		dir = resolved
	} else if !errors.Is(resolveErr, os.ErrNotExist) {
		return installation{}, resolveErr
	}
	if err := loadFoundation(); err != nil {
		return installation{}, err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := send(objc.ID(objc.GetClass("NSAutoreleasePool")), "new")
	defer send(pool, "drain")
	bundle := send(objc.ID(objc.GetClass("NSBundle")), "bundleWithPath:", ns(app))
	identifier := send(bundle, "bundleIdentifier")
	if identifier == 0 {
		return installation{}, errors.New("missing Desktop application identifier")
	}
	id := objc.Send[string](identifier, objc.RegisterName("UTF8String"))
	if id == "" || strings.ContainsAny(id, "/\x00") {
		return installation{}, errors.New("invalid Desktop application identifier")
	}
	label := id + ".unicd"
	if _, err := os.Stat(filepath.Join(agents, label+".plist")); err != nil {
		return installation{}, errors.New("missing Desktop launch agent definition")
	}
	return installation{bin, label, dir}, nil
}

func ns(value string) objc.ID {
	return send(objc.ID(objc.GetClass("NSString")), "stringWithUTF8String:", value)
}
func send(receiver objc.ID, name string, args ...any) objc.ID {
	return receiver.Send(objc.RegisterName(name), args...)
}

// Pin both ends to the signed images of this installation. A matching team
// or bundle identifier alone could also admit another build on the machine.
func (i installation) requirement(images ...string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	lib, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return "", err
	}
	defer func() { _ = purego.Dlclose(lib) }()
	pool := send(objc.ID(objc.GetClass("NSAutoreleasePool")), "new")
	defer send(pool, "drain")
	var create func(objc.ID, uint32, *objc.ID) int32
	var read func(objc.ID, uint32, *objc.ID) int32
	var release func(objc.ID)
	var copyPointer func(*objc.ID, uintptr, uintptr) uintptr
	purego.RegisterLibFunc(&create, lib, "SecStaticCodeCreateWithPath")
	purego.RegisterLibFunc(&read, lib, "SecCodeCopySigningInformation")
	purego.RegisterLibFunc(&release, purego.RTLD_DEFAULT, "CFRelease")
	purego.RegisterLibFunc(&copyPointer, purego.RTLD_DEFAULT, "memcpy")
	symbol, err := purego.Dlsym(lib, "kSecCodeInfoUnique")
	if err != nil {
		return "", err
	}
	var key objc.ID
	copyPointer(&key, symbol, 8)
	pin := func(name string) (string, error) {
		url := send(objc.ID(objc.GetClass("NSURL")), "fileURLWithPath:", ns(filepath.Join(i.bin, name)))
		var code, info objc.ID
		if create(url, 0, &code) != 0 {
			return "", errors.New("cannot identify bundled executable")
		}
		defer release(code)
		if read(code, 0, &info) != 0 {
			return "", errors.New("cannot read bundled signing identity")
		}
		defer release(info)
		hash := send(info, "objectForKey:", key)
		var bytes [20]byte
		if hash == 0 || int(send(hash, "length")) != len(bytes) {
			return "", errors.New("missing executable signing identity")
		}
		send(hash, "getBytes:length:", &bytes[0], uintptr(len(bytes)))
		return `cdhash H"` + hex.EncodeToString(bytes[:]) + `"`, nil
	}
	pins := make([]string, 0, len(images))
	for _, name := range images {
		item, err := pin(name)
		if err != nil {
			return "", err
		}
		pins = append(pins, item)
	}
	return "anchor apple generic and (" + strings.Join(pins, " or ") + ")", nil
}
