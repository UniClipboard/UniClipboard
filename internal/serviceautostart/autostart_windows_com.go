//go:build windows

package serviceautostart

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	coinitMultithreaded   = 0x0
	clsctxInprocServer    = 0x1
	dispatchMethod        = 0x1
	localeUserDefault     = 0x0400
	hresultRPCChangedMode = 0x80010106
	hresultFileNotFound   = 0x80070002

	// COM vtable slots (IUnknown: 0..2, IDispatch: 3..6).
	vtblRelease       = 2
	vtblGetIDsOfNames = 5
	vtblInvoke        = 6

	// ITaskService (inherits IDispatch).
	vtblTaskServiceGetFolder = 7

	// ITaskFolder (inherits IDispatch).
	vtblTaskFolderGetTask = 13

	// IRegisteredTask (inherits IDispatch).
	vtblRegisteredTaskGetEnabled = 10
	vtblRegisteredTaskGetXML     = 20
)

var (
	ole32DLL         = windows.NewLazySystemDLL("ole32.dll")
	coInitializeEx   = ole32DLL.NewProc("CoInitializeEx")
	coCreateInstance = ole32DLL.NewProc("CoCreateInstance")
	coUninitialize   = ole32DLL.NewProc("CoUninitialize")

	oleaut32DLL    = windows.NewLazySystemDLL("oleaut32.dll")
	sysAllocString = oleaut32DLL.NewProc("SysAllocString")
	sysFreeString  = oleaut32DLL.NewProc("SysFreeString")
	sysStringLen   = oleaut32DLL.NewProc("SysStringLen")

	guidNull = windows.GUID{}

	// CLSID_TaskScheduler {0F87369F-A4E5-4CFC-BD3E-73E6154572DD}
	clsidTaskScheduler = windows.GUID{
		Data1: 0x0f87369f,
		Data2: 0xa4e5,
		Data3: 0x4cfc,
		Data4: [8]byte{0xbd, 0x3e, 0x73, 0xe6, 0x15, 0x45, 0x72, 0xdd},
	}

	// IID_ITaskService {2FABA4C7-4DA9-4013-9697-20CC3FD40F85}
	iidITaskService = windows.GUID{
		Data1: 0x2faba4c7,
		Data2: 0x4da9,
		Data3: 0x4013,
		Data4: [8]byte{0x96, 0x97, 0x20, 0xcc, 0x3f, 0xd4, 0x0f, 0x85},
	}
)

type comDispParams struct {
	rgvarg            uintptr
	rgdispidNamedArgs uintptr
	cArgs             uint32
	cNamedArgs        uint32
}

// inspectCOM queries the per-user login task directly via Task Scheduler 2.0
// COM instead of spawning powershell.exe during startup.
func inspectCOM(ctx context.Context, dir string) (Registration, error) {
	if err := ctx.Err(); err != nil {
		return Registration{}, err
	}
	type result struct {
		reg Registration
		err error
	}
	done := make(chan result, 1)
	go func() {
		reg, err := inspectCOMSync(dir)
		done <- result{reg: reg, err: err}
	}()
	select {
	case <-ctx.Done():
		return Registration{}, fmt.Errorf("cannot inspect the Windows login task; check Task Scheduler and the current user's permissions: %w", ctx.Err())
	case res := <-done:
		return res.reg, res.err
	}
}

func inspectCOMSync(dir string) (Registration, error) {
	wrapErr := func(err error) error {
		return fmt.Errorf("cannot inspect the Windows login task; check Task Scheduler and the current user's permissions: %w", err)
	}

	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return Registration{}, wrapErr(err)
	}
	taskName := label(strings.ToLower(dir)) + "." + user.User.Sid.String()
	expectedArgs := "--login " + syscall.EscapeArg(dir)

	if err := ole32DLL.Load(); err != nil {
		return Registration{}, wrapErr(err)
	}
	if err := oleaut32DLL.Load(); err != nil {
		return Registration{}, wrapErr(err)
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := coInitializeEx.Call(0, coinitMultithreaded)
	if int32(uint32(hr)) >= 0 {
		defer coUninitialize.Call()
	} else if uint32(hr) != hresultRPCChangedMode {
		return Registration{}, wrapErr(hresultError("CoInitializeEx", hr))
	}

	var service uintptr
	hr, _, _ = coCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidTaskScheduler)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidITaskService)),
		uintptr(unsafe.Pointer(&service)),
	)
	if int32(uint32(hr)) < 0 || service == 0 {
		return Registration{}, wrapErr(hresultError("CoCreateInstance(TaskScheduler)", hr))
	}
	defer comRelease(service)

	if err := comInvokeNoArgs(service, "Connect"); err != nil {
		return Registration{}, wrapErr(err)
	}

	rootBSTR, err := allocBSTR(`\`)
	if err != nil {
		return Registration{}, wrapErr(err)
	}
	defer freeBSTR(rootBSTR)

	var folder uintptr
	hr, _, _ = syscall.SyscallN(comMethod(service, vtblTaskServiceGetFolder), service, rootBSTR, uintptr(unsafe.Pointer(&folder)))
	if int32(uint32(hr)) < 0 || folder == 0 {
		return Registration{}, wrapErr(hresultError("ITaskService.GetFolder", hr))
	}
	defer comRelease(folder)

	nameBSTR, err := allocBSTR(taskName)
	if err != nil {
		return Registration{}, wrapErr(err)
	}
	defer freeBSTR(nameBSTR)

	var task uintptr
	hr, _, _ = syscall.SyscallN(comMethod(folder, vtblTaskFolderGetTask), folder, nameBSTR, uintptr(unsafe.Pointer(&task)))
	if uint32(hr) == hresultFileNotFound {
		return Registration{Registered: false, Enabled: false}, nil
	}
	if int32(uint32(hr)) < 0 || task == 0 {
		return Registration{}, wrapErr(hresultError("ITaskFolder.GetTask", hr))
	}
	defer comRelease(task)

	var taskEnabled int16
	hr, _, _ = syscall.SyscallN(comMethod(task, vtblRegisteredTaskGetEnabled), task, uintptr(unsafe.Pointer(&taskEnabled)))
	if int32(uint32(hr)) < 0 {
		return Registration{}, wrapErr(hresultError("IRegisteredTask.get_Enabled", hr))
	}

	var xmlBSTR uintptr
	hr, _, _ = syscall.SyscallN(comMethod(task, vtblRegisteredTaskGetXML), task, uintptr(unsafe.Pointer(&xmlBSTR)))
	if int32(uint32(hr)) < 0 || xmlBSTR == 0 {
		return Registration{}, wrapErr(hresultError("IRegisteredTask.get_Xml", hr))
	}
	defer freeBSTR(xmlBSTR)

	xmlText := bstrToString(xmlBSTR)
	reg, err := parseWindowsTaskXML(xmlText, taskEnabled != 0, expectedArgs)
	if err != nil {
		return Registration{}, wrapErr(err)
	}
	return reg, nil
}

func comMethod(obj uintptr, slot uintptr) uintptr {
	vtbl := *(*uintptr)(unsafe.Pointer(obj))
	return *(*uintptr)(unsafe.Pointer(vtbl + slot*unsafe.Sizeof(uintptr(0))))
}

func comRelease(obj uintptr) {
	if obj != 0 {
		_, _, _ = syscall.SyscallN(comMethod(obj, vtblRelease), obj)
	}
}

func comInvokeNoArgs(disp uintptr, name string) error {
	nameUTF16, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	names := [1]*uint16{nameUTF16}
	var dispid int32
	hr, _, _ := syscall.SyscallN(
		comMethod(disp, vtblGetIDsOfNames),
		disp,
		uintptr(unsafe.Pointer(&guidNull)),
		uintptr(unsafe.Pointer(&names[0])),
		1,
		localeUserDefault,
		uintptr(unsafe.Pointer(&dispid)),
	)
	if int32(uint32(hr)) < 0 {
		return hresultError("IDispatch.GetIDsOfNames("+name+")", hr)
	}
	var params comDispParams
	hr, _, _ = syscall.SyscallN(
		comMethod(disp, vtblInvoke),
		disp,
		uintptr(uint32(dispid)),
		uintptr(unsafe.Pointer(&guidNull)),
		localeUserDefault,
		dispatchMethod,
		uintptr(unsafe.Pointer(&params)),
		0,
		0,
		0,
	)
	if int32(uint32(hr)) < 0 {
		return hresultError("IDispatch.Invoke("+name+")", hr)
	}
	return nil
}

func allocBSTR(s string) (uintptr, error) {
	ptr, err := windows.UTF16PtrFromString(s)
	if err != nil {
		return 0, err
	}
	bstr, _, _ := sysAllocString.Call(uintptr(unsafe.Pointer(ptr)))
	if bstr == 0 {
		return 0, fmt.Errorf("SysAllocString failed")
	}
	return bstr, nil
}

func freeBSTR(bstr uintptr) {
	if bstr != 0 {
		_, _, _ = sysFreeString.Call(bstr)
	}
}

func bstrToString(bstr uintptr) string {
	if bstr == 0 {
		return ""
	}
	n, _, _ := sysStringLen.Call(bstr)
	if n == 0 {
		return ""
	}
	return windows.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Pointer(bstr)), int(n)))
}

func hresultError(op string, hr uintptr) error {
	return fmt.Errorf("%s failed: HRESULT 0x%08x", op, uint32(hr))
}
