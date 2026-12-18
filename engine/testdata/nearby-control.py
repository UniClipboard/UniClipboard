"""Inject file stream faults at the real send and verified progress boundaries."""
import json
import pathlib
import subprocess
import sys

out = pathlib.Path(sys.argv[1]).resolve()
out.mkdir(mode=0o700, parents=True, exist_ok=True)
src = pathlib.Path("engine/internal/transport/lan").resolve()
files = {}


def instrument(name, edits):
    path = src / name
    text = path.read_text()
    for old, new in edits:
        if text.count(old) != 1:
            raise ValueError(f"missing unique fault anchor in {name}")
        text = text.replace(old, new)
    target = out / name
    target.write_text(text)
    files[str(path)] = str(target)


# One process, two real Engines. Only one sender installs each observer.
instrument("control.go", [
    ('"sync"', '''"sync"
    "sync/atomic"'''),
    ("if p.resume || !t.replyFile", """if interruptControl("lookup", nil) { return }
        if p.resume || !t.replyFile"""),
    ("type Conn struct {", """type faultCallback = func(string, *wire.LANControl) bool

    var controlFault atomic.Pointer[faultCallback]

    func (*Transport) ControlFaultForTest(cb faultCallback) {
        controlFault.Store(&cb)
    }

    func interruptControl(stage string, frame *wire.LANControl) bool {
        cb := controlFault.Load()
        return cb != nil && *cb != nil && (*cb)(stage, frame)
    }

    type Conn struct {"""),
    ("if err := c.stream.Wire.WriteJSON(frame); err != nil {", """
    if reply,ok:=frame.(resumeReply);ok && interruptControl("resume", nil) {
        reply.ID=wire.NewID()
        frame=reply
    }
    if msg, ok := frame.(wire.LANControl); ok {
        if interruptControl(msg.T, &msg) {
            c.close()
            return landirect.ErrUnreachable
        }
        frame = msg
    }
    if err := c.stream.Wire.WriteJSON(frame); err != nil {"""),
])
instrument("file_control.go", [
    ('return c, release, ""', '''if interruptControl("opened", nil) { c.close() }
    return c, release, ""'''),
    ('if c.writeFrame(ctx, msg) != nil {\n\t\treturn false', '''if interruptControl("challenge", nil) { msg.Proof[0] ^= 1 }
    if c.writeFrame(ctx, msg) != nil {
        return false'''),
])
instrument("upload.go", [
    ('"net/http"', '"net/http"\n "strings"'),
    ('server := dataServer{endpoint: ep, handler: handler,', """original:=handler
    handler=http.HandlerFunc(func(w http.ResponseWriter,r *http.Request) {
        if strings.Contains(r.URL.Path,"/chunks/") {
            interruptControl(r.Method, nil)
            if r.Method=="GET" && strings.HasSuffix(r.URL.Path,"/chunks/0") {
                interruptControl("first-chunk",nil)
            }
        }
        if r.Method=="POST" { interruptControl("batch",nil) }
        original.ServeHTTP(w,r)
    })
    server := dataServer{endpoint: ep, handler: handler,"""),
])
instrument("download.go", [
    ("roots, err = landirect.Pull(ctx, client, d.id, d.offer.SessionToken, d.dest, progress)", """roots, err = landirect.Pull(ctx, client, d.id, d.offer.SessionToken, d.dest, func(n int64) {
        progress(n)
        if n >= 16 << 20 && interruptControl("pull", nil) { d.local.close() }
    })"""),
])
subprocess.run(["gofmt", "-w", *files.values()], check=True)
(out / "overlay.json").write_text(json.dumps({"Replace": files}) + "\n")
