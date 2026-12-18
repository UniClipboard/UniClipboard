"""Build the data-only Go overlay for TestNearbyDataFaultsEndToEnd."""

import json
from pathlib import Path
import sys


out = Path(sys.argv[1]).resolve()
out.mkdir(mode=0o700, exist_ok=True)
files = {}


def instrument(name, edits):
    path = Path("internal/landirect", name).resolve()
    text = path.read_text()
    for before, after in edits:
        if text.count(before) != 1:
            raise ValueError(f"unexpected fixture anchor in {name}: {before}")
        text = text.replace(before, after)
    target = out / name
    target.write_text(text)
    files[str(path)] = str(target)


# Only the two local Engine roles in the same test process share this probe.
# Keep discovery, control, authorization, retry policy and timers unmodified.
instrument("transport.go", [
    ("type Endpoint struct {", """type dataProbe interface {
        Count(string, int64) int64
        Transfer(string)
        BeforeChunk(context.Context, int64)
        Body(int64, io.ReadCloser, io.Closer) io.Reader
        ReadBytes(int64, int64)
    }
    type dataFault struct {
        dataProbe
        mode string
    }
    var nearbyData atomic.Pointer[dataFault]

    func (*Endpoint) SetNearbyDataFaultForTest(mode string, probe any) {
        if probe == nil {
            nearbyData.Store(nil)
            return
        }
        nearbyData.Store(&dataFault{probe.(dataProbe), mode})
    }

    type Endpoint struct {"""),
    ("return newEndpoint(localLANAddresses(), time.Now())", """now := time.Now()
    f := nearbyData.Load()
    if f != nil && f.mode == "expired" {
        now = now.Add(-lanCertLifetime-time.Minute)
    }
    ep, err := newEndpoint(localLANAddresses(), now)
    if err == nil && f != nil {
        sender := f.Count("endpoints", 1) == 1
        if f.mode == "unreachable" || sender && strings.HasPrefix(f.mode, "reverse") {
            // Keep the offered addresses. The real TCP dial must fail.
            for _, l := range ep.listeners { _ = l.tcp.Close() }
            f.Count("listeners_closed", 1)
        }
    }
    return ep, err"""),
    ("return e.tlsConfig(protocol, server, func(sum [sha256.Size]byte) bool {", """
    if f := nearbyData.Load(); f != nil && protocol == http2.NextProtoTLS &&
        (server && f.mode == "client-pin" || !server && f.mode == "server-pin") {
        pin[0] ^= 1
    }
    return e.tlsConfig(protocol, server, func(sum [sha256.Size]byte) bool {"""),
    ("!verifyPin(sha256.Sum256(cert.Raw)) {", """!verifyPin(sha256.Sum256(cert.Raw)) {
                if f := nearbyData.Load(); f != nil && protocol == http2.NextProtoTLS {
                    f.Count("tls_rejected", 1)
                }"""),
    ("subtle.ConstantTimeCompare(got, header) != 1 {", """subtle.ConstantTimeCompare(got, header) != 1 {
        if f := nearbyData.Load(); f != nil && err == nil && len(header) > len(http2.ClientPreface) {
            f.Count("binding_rejected", 1)
        }"""),
    ("if binding == nil || handler == nil {", """if f := nearbyData.Load(); f != nil && binding != nil {
        f.Count("reverse_dials", 1)
        switch f.mode {
        case "reverse-token": binding[len(binding)-1] ^= 1
        case "reverse-id": binding[len(reverseBindingMagic)] ^= 1
        }
    }
    if binding == nil || handler == nil {"""),
    ("func (e *Endpoint) Dial(ctx context.Context, addrs []string, peerFP string) (*Client, error) {",
     """func (e *Endpoint) Dial(ctx context.Context, addrs []string, peerFP string) (*Client, error) {
        if f := nearbyData.Load(); f != nil { f.Count("forward_dials", 1) }"""),
    ("conns, err := e.acceptFour(setup, peerFP, binding)", """
    if f := nearbyData.Load(); f != nil { f.Count("reverse_accepts", 1) }
    conns, err := e.acceptFour(setup, peerFP, binding)"""),
    ("client.stop = context.AfterFunc", """if f := nearbyData.Load(); f != nil {
        for _, c := range conns {
            state := c.ConnectionState()
            if state.Version == tls.VersionTLS13 && state.NegotiatedProtocol == http2.NextProtoTLS &&
                len(state.PeerCertificates) == 1 { f.Count("ready_sockets", 1) }
        }
    }
    client.stop = context.AfterFunc"""),
])


instrument("server.go", [
    ("_ = enc.Encode(page)", """if f := nearbyData.Load(); f != nil && strings.HasPrefix(f.mode, "manifest-") {
        page.Entries = append([]Entry(nil), page.Entries...)
        switch f.mode {
        case "manifest-path": page.Entries[0].Path = "../invalid"
        case "manifest-parent": page.Entries[0].Path = "missing/child"
        case "manifest-count": page.Entries = append(page.Entries, page.Entries[0])
        case "manifest-total": page.Entries[0].Size--
        case "manifest-cursor": page.NextCursor = len(page.Entries)+1
        }
        f.Count("changed_pages", 1)
    }
    _ = enc.Encode(page)"""),
    ("return payloadHandler{", """if f := nearbyData.Load(); f != nil {
        f.Count("handlers", 1)
        f.Transfer(transferID)
    }
    return payloadHandler{"""),
    ("if err := h.source.Verify(ctx, id); err != nil {", """
    if f := nearbyData.Load(); f != nil { f.Count("source_accesses", 1) }
    if err := h.source.Verify(ctx, id); err != nil {"""),
])


instrument("client.go", [
    ('"strconv"', '"strconv"\n "syscall"'),
    # Stage a real prefix of each concurrent chunk. Exercise the existing
    # disk error translator without exhausting storage on the host.
    ("n, err := w.Writer.Write(b)", """var n int
    var err error
    if f := nearbyData.Load(); f != nil && f.mode == "disk-write" && len(b)>0 {
        n,err = w.Writer.Write(b[:1])
        if err==nil {
            f.Count("partial_writes",1)
            err=syscall.ENOSPC
        }
    } else { n,err=w.Writer.Write(b) }"""),
    ("p := pullClient{", """if f := nearbyData.Load(); f != nil {
        f.Transfer(transferID)
        f.Count("pulls", 1)
        // Change one digit without invalidating the encoding or length.
        change := func(s string) string {
            if s[0] == '0' { return "1" + s[1:] }
            return "0" + s[1:]
        }
        switch f.mode {
        case "token": token = change(token)
        case "transfer-id": transferID = change(transferID)
        }
    }
    p := pullClient{"""),
    ("if resp.StatusCode != http.StatusOK {", """if resp.StatusCode != http.StatusOK {
        if f := nearbyData.Load(); f != nil {
            f.Count("http_"+strconv.Itoa(resp.StatusCode), 1)
        }"""),
    ("p.stage.state.Verified += length\n\t}", """p.stage.state.Verified += length
        if f := nearbyData.Load(); f != nil { f.Count("reused", length) }
    }"""),
    ("blocks[index] = digest", """blocks[index] = digest
    if f := nearbyData.Load(); f != nil {
        _, size := chunkBounds(entry.Size, index)
        f.Count("verified", size)
    }"""),
    ("resp, err := p.request(ctx, http.MethodGet, chunkURL", """f := nearbyData.Load()
    if f != nil { f.BeforeChunk(ctx, index) }
    resp, err := p.request(ctx, http.MethodGet, chunkURL"""),
    ("limited := &io.LimitedReader{R: resp.Body, N: length}", """limited := &io.LimitedReader{R: resp.Body, N: length}
    if f != nil { limited.R = f.Body(index, resp.Body, p.client.(*Client)) }"""),
    ("n, err := io.CopyBuffer(dst, limited, make([]byte, BufferSize))", """n, err := io.CopyBuffer(dst, limited, make([]byte, BufferSize))
    if f != nil { f.ReadBytes(index, n) }"""),
    ("return name, nil", """if f := nearbyData.Load(); f != nil { f.Count("published", 1) }
            return name, nil"""),
])

(out / "overlay.json").write_text(json.dumps({"Replace": files}))
