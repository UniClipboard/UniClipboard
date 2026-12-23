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
    path = (src / name).resolve()
    text = path.read_text()
    for old, new in edits:
        if text.count(old) != 1:
            raise ValueError(f"missing unique fault anchor in {name}")
        text = text.replace(old, new)
    target = out / path.name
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
    ("if c.ctx.Err() != nil {", """if msg, ok := frame.(wire.LANControl); ok && msg.T == wire.LANOffer && interruptControl("pre-write", nil) {
        c.close()
    }
    if c.ctx.Err() != nil {"""),
    ("if err := c.stream.Wire.WriteJSON(frame); err != nil {", """
    if reply,ok:=frame.(resumeReply);ok && interruptControl("resume", nil) {
        reply.ID=wire.NewID()
        frame=reply
    }
    if msg, ok := frame.(wire.LANControl); ok {
        if interruptControl(msg.T, &msg) {
            c.close()
            return true, landirect.ErrUnreachable
        }
        frame = msg
        // Pad only the offer. Keep the four-byte length prefix and reader real.
        if msg.T == wire.LANOffer && interruptControl("frame-limit", nil) {
            limit:=wire.MaxLANControl
            if interruptControl("frame-over",nil){limit++}
            raw, err:=json.Marshal(msg)
            if err!=nil {return false, err}
            raw=append(raw[:len(raw)-1], []byte(`,"pad":"`)...)
            for len(raw)<limit-2 {raw=append(raw,'a')}
            raw=append(raw,'"','}')
            if len(raw)!=limit {panic("unexpected padded offer length")}
            frame=json.RawMessage(raw)
        }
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
instrument("files.go", [
    ("if out := t.files.outgoing[task.id]; out != nil && out.link == p || t.files.incoming != nil {",
     'if out := t.files.outgoing[task.id]; out != nil && out.link == p || t.files.incoming != nil || interruptControl("receiver-busy", nil) {'),
])
instrument("upload.go", [
    ("if t.files.outgoing[id] != nil || len(t.files.outgoing) >= maxOutgoing {",
     'if interruptControl("upload-busy", nil) || t.files.outgoing[id] != nil || len(t.files.outgoing) >= maxOutgoing {'),
    ("\n\t\t\trelease()\n","\n release()\n interruptControl(\"released\",nil)\n"),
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
# Count identity dials separately from negotiated file streams and data dials.
instrument(pathlib.Path("internal/landirect/identity.go").resolve(), [
    ('"net/netip"', '"net/netip"\n "sync/atomic"'),
    ('type PeerEndpoint struct {', """var testPeerDials,testFileDials atomic.Int64
    func (*PeerEndpoint) NearbyDialsForTest() (int64,int64) {
        return testPeerDials.Load(),testFileDials.Load()
    }
    type PeerEndpoint struct {"""),
    ('if !access.canDial() {', 'testPeerDials.Add(1)\n if !access.canDial() {'),
])
instrument(pathlib.Path("internal/landirect/transport.go").resolve(), [
    ('func (e *Endpoint) dialFour(ctx context.Context, addrs []string, peerFP string) ([]*tls.Conn, error) {',
     'func (e *Endpoint) dialFour(ctx context.Context, addrs []string, peerFP string) ([]*tls.Conn, error) {\n testFileDials.Add(1)'),
])
instrument("discovery/presence.go", [
    ('"context"', '"context"\n "os"'),
    ('return p.Advertise(ctx, p.mdns)', """if os.Getenv("UNIC_NEARBY_QUIET")=="1" {
        <-ctx.Done()
        return ctx.Err()
    }
    return p.Advertise(ctx, p.mdns)"""),
    ('iface, prefix, err := landirect.PairingLink()\n\treturn err == nil', """if os.Getenv("UNIC_NEARBY_CHANGED_LINK")=="1" {return false}
    iface, prefix, err := landirect.PairingLink()
    return err == nil"""),
])
# One plugin process per peer. Record only the length of each real TCP write.
# Missing counters and idle connections must fail both calibration windows.
instrument(pathlib.Path("plugins/examples/loopback/loopback.go").resolve(), [
    ('_, err := w.Write(append(h[:], b...))', '''n, err := w.Write(append(h[:], b...))
    f, openErr := os.OpenFile("tcp-writes", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
    if openErr != nil {return openErr}
    recordErr := binary.Write(f, binary.BigEndian, uint64(n))
    err = errors.Join(err, recordErr, f.Close())'''),
])
instrument(pathlib.Path("engine/nearby_routes_test.go").resolve(), [
    ('"encoding/json"', '"encoding/binary"\n "encoding/json"'),
    ('exchange("tcp-only", "1")', '''exchange("tcp-only", "1")
    written := func() uint64 {
        raw,err:=os.ReadFile(filepath.Join(filepath.Dir(trace),"tcp-writes"))
        if err!=nil || len(raw)==0 || len(raw)%8!=0 {t.Fatal("missing TCP write lengths")}
        var n uint64
        for len(raw)>0 {n+=binary.BigEndian.Uint64(raw); raw=raw[8:]}
        return n
    }
    start:=written()
    exchange("metered","1")'''),
    ('exchange("protected", "1")', '''first:=written()
    if first<=start+64 {t.Fatal("TCP file control produced no measurable body")}
    exchange("protected", "1")'''),
    ('exchange("isolated", "1")', '''if written()!=first {t.Fatal("over-limit sends wrote to the TCP peer")}
    exchange("isolated", "1")'''),
    ('t.Cleanup(func() { checkNearbyTCP(t, trace, 2) })', '''last:=written()
    if last<=first+64 {t.Fatal("no TCP file after the negative window")}
    t.Logf("role=%s before_tcp_bytes=%d protected_tcp_bytes=0 after_tcp_bytes=%d", role,first-start,last-first)
    t.Cleanup(func() { checkNearbyTCP(t, trace, 2) })'''),
])
subprocess.run(["gofmt", "-w", *files.values()], check=True)
(out / "overlay.json").write_text(json.dumps({"Replace": files}) + "\n")
