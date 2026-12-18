"""Build-only fault injection for the isolated two-profile nearby fixture."""
import json
from pathlib import Path
import sys

out = Path(sys.argv[1]).resolve()
files = {}


def instrument(name, edits):
    path = Path(name).resolve()
    text = path.read_text()
    for before, after in edits:
        if text.count(before) != 1:
            raise ValueError(f"unexpected fixture anchor in {name}: {before}")
        text = text.replace(before, after)
    target = out / path.name
    target.write_text(text)
    files[str(path)] = str(target)


instrument("internal/clipstream/lan_clip.go", [
    ('"net"', '"net"\n "os"'),
    ('stream.WritingBody = true', '''stream.WritingBody = true
    if mode:=os.Getenv("UNIC_NEARBY_FAULT"); (mode=="image" || mode=="midbody") && size>1<<20 {
        report:=progress.OnProgress
        progress.OnProgress=func(sent int64,index int) {
            report(sent,index)
            if sent<1<<20{return}
            progress.OnProgress=report
            if mode=="midbody" { println("fixture_abort_body"); interrupt();return }
            dir:=os.Getenv("UNIC_NEARBY_GATE")
            if dir=="" {panic("missing fixture gate")}
            if err:=os.Mkdir(dir+"/paused",0700);err!=nil{panic("cannot signal pause")}
            for ctx.Err()==nil {
                if _,err:=os.Stat(dir+"/resume");err==nil{return}
                time.Sleep(10*time.Millisecond)
            }
        }
    }'''),
    ('ack.Status = wire.ClipAckReceived', '''ack.Status = wire.ClipAckReceived
            println("fixture_commit")
            if mode:=os.Getenv("UNIC_NEARBY_FAULT");mode=="lost" || mode=="unconfirmed" {
                println("fixture_drop_ack")
                return stream.Close()
            }'''),
    ('grant, err := Authorize(ctx, msg, src)', '''grant, err := Authorize(ctx, msg, src)
    if err==nil {println("fixture_grant")}'''),
])
instrument("engine/internal/transport/lan/clip.go", [
    ('"context"', '"context"\n "os"'),
    ('status = wire.ClipAckReceived', '''status = wire.ClipAckReceived
        if os.Getenv("UNIC_NEARBY_FAULT")=="unconfirmed" {
            println("fixture_drop_response")
            return
        }
        println("fixture_confirmed")'''),
])
instrument("engine/internal/transport/lan/discovery/presence.go", [
    ('"net/netip"', '"net/netip"\n "os"'),
    ('return p.Advertise(ctx, p.mdns)', '''if os.Getenv("UNIC_NEARBY_FAULT")=="oneway" {return nil}
    return p.Advertise(ctx, p.mdns)'''),
    ('return p.Run(ctx, p.mdns.browser())', '''if os.Getenv("UNIC_NEARBY_FAULT")=="oneway" {return nil}
    return p.Run(ctx, p.mdns.browser())'''),
])
# Named-file simulator builds do not otherwise include package test helpers.
if "package" not in sys.argv:
    files[str(Path("engine/nearby_fixture.go").resolve())] = str(Path("engine/nearby_fault_test.go").resolve())
else:
    instrument("engine/internal/delivery/peer_send.go", [
        ('"io"', '"io"\n "os"'),
        ('link := b.s.Nearby.Current(peer, d.nearby)', '''if mode:=os.Getenv("UNIC_NEARBY_FAULT"); mode=="revoked" || mode=="replaced" {
            dir:=os.Getenv("UNIC_NEARBY_GATE")
            if dir=="" || os.Mkdir(dir+"/queued",0700)!=nil {panic("missing private gate")}
            for ctx.Err()==nil {
                if _,err:=os.Stat(dir+"/resume");err==nil{break}
                time.Sleep(10*time.Millisecond)
            }
        }
        if os.Getenv("UNIC_NEARBY_FAULT")=="queued" {
            println("fixture_preoffer_loss")
            b.s.Nearby.Stop(peer)
        }
        link := b.s.Nearby.Current(peer, d.nearby)'''),
    ])
(out / "overlay.json").write_text(json.dumps({"Replace": files}))
