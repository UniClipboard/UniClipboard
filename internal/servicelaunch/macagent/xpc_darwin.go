//go:build darwin && !ios

package macagent

import (
	"errors"
	"os"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// The CLI payload is built with CGO_ENABLED=0. Resolve the public libxpc
// functions only for a bundled launch, leaving ordinary CLI startup untouched.
type xpcAPI struct {
	create                    func(string, uintptr, uint64) uintptr
	setHandler                func(uintptr, objc.Block)
	require                   func(uintptr, string) int32
	activate, cancel, release func(uintptr)
	uid                       func(uintptr) uint32
	pid                       func(uintptr) int32
	request                   func(uintptr, uintptr, uintptr, objc.Block)
	send                      func(uintptr, uintptr)
	message                   func() uintptr
	reply                     func(uintptr) uintptr
	kind                      func(uintptr) uintptr
	setFD                     func(uintptr, string, int32)
	dupFD                     func(uintptr, string) int32
	setString                 func(uintptr, string, string)
	stringFor                 func(uintptr, string) string
	setBool                   func(uintptr, string, bool)
	boolFor                   func(uintptr, string) bool
	dictionary, connection    uintptr
}

var loadXPC = sync.OnceValues(func() (*xpcAPI, error) {
	var x xpcAPI
	for name, ptr := range map[string]any{
		"xpc_connection_create_mach_service":               &x.create,
		"xpc_connection_set_event_handler":                 &x.setHandler,
		"xpc_connection_set_peer_code_signing_requirement": &x.require,
		"xpc_connection_activate":                          &x.activate,
		"xpc_connection_cancel":                            &x.cancel,
		"xpc_connection_get_euid":                          &x.uid,
		"xpc_connection_get_pid":                           &x.pid,
		"xpc_connection_send_message_with_reply":           &x.request,
		"xpc_connection_send_message":                      &x.send,
		"xpc_dictionary_create_empty":                      &x.message,
		"xpc_dictionary_create_reply":                      &x.reply,
		"xpc_dictionary_set_fd":                            &x.setFD,
		"xpc_dictionary_dup_fd":                            &x.dupFD,
		"xpc_dictionary_set_string":                        &x.setString,
		"xpc_dictionary_get_string":                        &x.stringFor,
		"xpc_dictionary_set_bool":                          &x.setBool,
		"xpc_dictionary_get_bool":                          &x.boolFor,
		"xpc_get_type":                                     &x.kind,
		"xpc_release":                                      &x.release,
	} {
		addr, err := purego.Dlsym(purego.RTLD_DEFAULT, name)
		if err != nil {
			return nil, err
		}
		purego.RegisterFunc(ptr, addr)
	}
	var err error
	if x.dictionary, err = purego.Dlsym(purego.RTLD_DEFAULT, "_xpc_type_dictionary"); err != nil {
		return nil, err
	}
	if x.connection, err = purego.Dlsym(purego.RTLD_DEFAULT, "_xpc_type_connection"); err != nil {
		return nil, err
	}
	return &x, nil
})

func (x *xpcAPI) handle(conn uintptr, handler func(uintptr)) {
	block := objc.NewBlock(func(_ objc.Block, event uintptr) { handler(event) })
	defer block.Release()
	x.setHandler(conn, block)
	x.activate(conn)
}

func (x *xpcAPI) file(msg uintptr, key string) (*os.File, error) {
	fd := x.dupFD(msg, key)
	if fd < 0 {
		return nil, errors.New("missing agent pipe")
	}
	return os.NewFile(uintptr(fd), key), nil
}
