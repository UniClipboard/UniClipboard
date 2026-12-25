import Foundation
import UnicCore
import dnssd

// Registration alone does not browse or request local network permission.
final class LANBrowserHost: NSObject, MobileLANBrowserProtocol {
  func browse(_ iface: String?, sink: MobileLANBrowseSink?) -> MobileLANBrowseOperationProtocol? {
    guard let iface, let sink else { return nil }
    let index = if_nametoindex(iface)
    guard index != 0 else { return nil }
    let run = BonjourRun(index, sink)
    run.start()
    return run
  }
}

// DNSServiceRef callbacks and deallocation are serialized on one queue.
// Hold each resolution until its service disappears or the generation stops.
private final class BonjourRun: NSObject, MobileLANBrowseOperationProtocol {
  let queue = DispatchQueue(label: "app.uniclipboard.lan.browse")
  let index: UInt32
  let sink: MobileLANBrowseSink
  private var browser: DNSServiceRef?
  private var services: [String: Resolution] = [:]

  init(_ index: UInt32, _ sink: MobileLANBrowseSink) {
    self.index = index
    self.sink = sink
  }

  private func fail(_ code: DNSServiceErrorType) {
    sink.failed(code, denied: code == kDNSServiceErr_PolicyDenied || code == kDNSServiceErr_NotPermitted)
  }

  func start() {
    queue.async {
      let result = DNSServiceBrowse(&self.browser, 0, self.index, "_uniclip._tcp", "local.", {
        _, flags, index, error, name, _, _, context in
        guard let context else { return }
        let run = Unmanaged<BonjourRun>.fromOpaque(context).takeUnretainedValue()
        guard error == 0 else { run.fail(error); return }
        guard index == run.index, let name else { return }
        let id = String(cString: name)
        if flags & kDNSServiceFlagsAdd != 0 {
          run.add(id)
        } else {
          run.remove(id)
        }
      }, Unmanaged.passUnretained(self).toOpaque())
      guard result == 0 else { self.fail(result); return }
      guard let ref = self.browser else { self.sink.unavailable(); return }
      let status = DNSServiceSetDispatchQueue(ref, self.queue)
      if status != 0 { self.fail(status) }
    }
  }

  private func add(_ id: String) {
    guard id.utf8.count == 32, id.allSatisfy({ $0.isHexDigit }),
          services.count < 64, services[id] == nil else { return }
    let item = Resolution(self, id)
    services[id] = item
    item.start()
  }

  func remove(_ id: String) {
    guard let item = services.removeValue(forKey: id) else { return }
    item.stop()
    sink.lost(id)
  }

  func stop() {
    queue.async {
      if let ref = self.browser { DNSServiceRefDeallocate(ref) }
      self.browser = nil
      for item in self.services.values { item.stop() }
      self.services.removeAll()
    }
  }
}

private final class Resolution {
  unowned let run: BonjourRun
  let id: String
  var resolver: DNSServiceRef?
  var address: DNSServiceRef?
  var port = 0
  var pairing = false

  init(_ run: BonjourRun, _ id: String) {
    self.run = run
    self.id = id
  }

  func start() {
    let error = DNSServiceResolve(&resolver, 0, run.index, id, "_uniclip._tcp", "local.", {
      _, _, index, error, _, host, port, length, txt, context in
      guard let context else { return }
      let item = Unmanaged<Resolution>.fromOpaque(context).takeUnretainedValue()
      guard error == 0, index == item.run.index, let host, let txt, port != 0 else {
        item.run.remove(item.id)
        return
      }
      let fields = NetService.dictionary(fromTXTRecord: Data(bytes: txt, count: Int(length)))
      guard fields["v"] == Data([49]) else { item.run.remove(item.id); return }
      item.port = Int(UInt16(bigEndian: port))
      item.pairing = fields["p"] == Data([49])
      item.lookup(String(cString: host))
    }, Unmanaged.passUnretained(self).toOpaque())
    guard error == 0, let resolver, DNSServiceSetDispatchQueue(resolver, run.queue) == 0 else {
      run.remove(id)
      return
    }
  }

  private func lookup(_ host: String) {
    guard host.hasSuffix(".local."), host.utf8.count == 39,
          host.dropLast(7).allSatisfy({ $0.isHexDigit }) else { run.remove(id); return }
    if let address { DNSServiceRefDeallocate(address) }
    address = nil
    run.sink.lost(id)
    let error = DNSServiceGetAddrInfo(&address, 0, run.index, DNSServiceProtocol(kDNSServiceProtocol_IPv4), host, {
      _, flags, index, error, _, addr, ttl, context in
      guard let context else { return }
      let item = Unmanaged<Resolution>.fromOpaque(context).takeUnretainedValue()
      guard error == 0, index == item.run.index, let addr, ttl > 0,
            flags & kDNSServiceFlagsAdd != 0 else { item.run.sink.lost(item.id); return }
      var literal = [CChar](repeating: 0, count: Int(NI_MAXHOST))
      guard getnameinfo(addr, socklen_t(addr.pointee.sa_len), &literal, socklen_t(literal.count),
                        nil, 0, NI_NUMERICHOST) == 0 else { return }
      item.run.sink.found(item.id, address: String(cString: literal), port: item.port, pairing: item.pairing, ttlSeconds: Int64(ttl))
    }, Unmanaged.passUnretained(self).toOpaque())
    guard error == 0, let address, DNSServiceSetDispatchQueue(address, run.queue) == 0 else {
      run.remove(id)
      return
    }
  }

  func stop() {
    if let ref = address { DNSServiceRefDeallocate(ref) }
    if let ref = resolver { DNSServiceRefDeallocate(ref) }
    address = nil
    resolver = nil
  }
}
