package mobilebench

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const imagePath = "system-images/android-35/google_apis/arm64-v8a"

type emulator struct {
	dir     string
	name    string
	process *exec.Cmd
}

func apk(side string) string {
	if side == "base" {
		return os.Getenv("UNIC_ANDROID_BASE_APK")
	}
	return os.Getenv("UNIC_ANDROID_APK")
}

func inspectAPK(ctx context.Context, script, side, id string) (Build, error) {
	var build Build
	if !filepath.IsAbs(apk(side)) {
		return build, errors.New("provide absolute Release APK path")
	}
	data, err := command(ctx, "node", script, "inspect", apk(side))
	want := ""
	if id == AndroidSync {
		want = "d5-local-derp-v1"
	}
	if err != nil || json.Unmarshal([]byte(data), &build) != nil || build.SHA256 == "" || build.Probe != want {
		return build, errors.New("invalid development Release APK or build receipt")
	}
	return build, nil
}

func (lab *Lab) adb(ctx context.Context, args ...string) (string, error) {
	return command(ctx, "adb", append([]string{"-s", lab.device}, args...)...)
}

func (lab *Lab) startAVD(ctx context.Context) error {
	if os.Getenv("UNIC_ANDROID_LAB") != "create" {
		return errors.New("private AVD required")
	}
	if err := checkPower(ctx); err != nil {
		return err
	}
	dir, err := os.MkdirTemp("/private/tmp", "unic-bench-")
	if err != nil {
		return err
	}
	avd := &emulator{dir: dir, name: filepath.Base(dir)}
	lab.avd = avd
	env := append(os.Environ(), "ANDROID_AVD_HOME="+dir)
	create := exec.CommandContext(ctx, "avdmanager", "create", "avd", "-n", avd.name, "-k", strings.ReplaceAll(imagePath, "/", ";"), "-d", "pixel_6")
	create.Env = env
	create.Stdin = strings.NewReader("no\n")
	if create.Run() != nil {
		return errors.New("cannot create disposable Pixel 6 AVD")
	}
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return err
	}
	defer func() { _ = listener.Close() }()
	port := strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	process := exec.Command("emulator", "-avd", avd.name, "-no-window", "-no-snapshot", "-no-audio", "-no-boot-anim", "-gpu", "swiftshader_indirect", "-report-console", "tcp:"+port)
	process.Env = env
	if err := process.Start(); err != nil {
		return err
	}
	avd.process = process
	deadline := time.Now().Add(150 * time.Second)
	if err := listener.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return err
	}
	conn, err := listener.Accept()
	if err != nil {
		return errors.New("missing emulator console")
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetReadDeadline(deadline); err != nil {
		return err
	}
	var buf [16]byte
	size, err := conn.Read(buf[:])
	number, parseErr := strconv.Atoi(strings.TrimSpace(string(buf[:size])))
	if err != nil || parseErr != nil || number < 5554 || number > 5682 || number%2 != 0 {
		return errors.New("invalid console port")
	}
	lab.device = "emulator-" + strconv.Itoa(number)
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	for ctx.Err() == nil {
		if lab.ownsAVD(ctx) {
			boot, _ := lab.adb(ctx, "shell", "getprop", "sys.boot_completed")
			if boot == "1" {
				lab.Runtime, err = lab.adb(ctx, "shell", "getprop", "ro.build.fingerprint")
				if err != nil || lab.Runtime == "" {
					return errors.New("missing emulator fingerprint")
				}
				lab.Model = "Pixel 6/headless/SwiftShader"
				return nil
			}
		}
		time.Sleep(time.Second)
	}
	return errors.New("private AVD boot failed")
}

func (lab *Lab) ownsAVD(ctx context.Context) bool {
	name, err := lab.adb(ctx, "emu", "avd", "name")
	return err == nil && strings.TrimSpace(strings.Split(name, "\n")[0]) == lab.avd.name
}

func (avd *emulator) close() error {
	if avd.process != nil {
		if err := avd.process.Process.Kill(); err != nil {
			return err
		}
		_ = avd.process.Wait()
	}
	return os.RemoveAll(avd.dir)
}
