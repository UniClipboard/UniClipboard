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
    let denied =
      code == kDNSServiceErr_NoAuth || code == kDNSServiceErr_PolicyDenied || code == kDNSServiceErr_NotPermitted
    sink.failed(code, denied: denied)
  }

  func start() {
    queue.async {
      let result = DNSServiceBrowse(
        &self.browser, 0, self.index, "_uniclip._tcp", "local.",
        { _, flags, index, error, name, _, _, context in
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
  private var refresh: DispatchWorkItem?
  private var currentHost: String?
  private var currentAddress: String?

  init(_ run: BonjourRun, _ id: String) {
    self.run = run
    self.id = id
  }

  func start() {
    let error = DNSServiceResolve(
      &resolver, 0, run.index, id, "_uniclip._tcp", "local.",
      { _, _, index, error, _, host, port, length, txt, context in
        guard let context else { return }
        let item = Unmanaged<Resolution>.fromOpaque(context).takeUnretainedValue()
        guard error == 0, index == item.run.index, let host, let txt, port != 0 else {
          item.run.remove(item.id)
          return
        }
        let fields = NetService.dictionary(fromTXTRecord: Data(bytes: txt, count: Int(length)))
        guard fields.count == 2, fields["v"] == Data([49]),
              fields["p"] == Data([48]) || fields["p"] == Data([49]) else {
          item.run.remove(item.id)
          return
        }
        let target = String(cString: host)
        let resolvedPort = Int(UInt16(bigEndian: port))
        let pairing = fields["p"] == Data([49])
        if item.currentHost == target, item.port == resolvedPort, item.pairing == pairing { return }
        item.port = resolvedPort
        item.pairing = pairing
        item.currentHost = target
        item.withdraw()
        item.lookup(target)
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
    let families = DNSServiceProtocol(kDNSServiceProtocol_IPv4 | kDNSServiceProtocol_IPv6)
    let error = DNSServiceGetAddrInfo(
      &address, 0, run.index, families, host,
      { ref, flags, index, error, _, addr, ttl, context in
        guard let context else { return }
        let item = Unmanaged<Resolution>.fromOpaque(context).takeUnretainedValue()
        guard ref == item.address else { return }
        // A negative reply for one family must not remove the other.
        if error == kDNSServiceErr_NoSuchRecord { return }
        guard error == 0, index == item.run.index, let addr else { item.run.remove(item.id); return }
        var literal = [CChar](repeating: 0, count: Int(NI_MAXHOST))
        guard getnameinfo(addr, socklen_t(addr.pointee.sa_len), &literal, socklen_t(literal.count),
                          nil, 0, NI_NUMERICHOST) == 0 else { return }
        let value = String(cString: literal)
        guard ttl > 0, flags & kDNSServiceFlagsAdd != 0 else {
          if value == item.currentAddress { item.withdraw() }
          return
        }
        item.currentAddress = value
        item.run.sink.found(item.id, address: value, port: item.port, pairing: item.pairing, ttlSeconds: Int64(ttl))
        item.scheduleRefresh(ttl)
      }, Unmanaged.passUnretained(self).toOpaque())
    guard error == 0, let address, DNSServiceSetDispatchQueue(address, run.queue) == 0 else {
      run.remove(id)
      return
    }
  }

  private func withdraw() {
    refresh?.cancel()
    refresh = nil
    if currentAddress != nil { run.sink.lost(id) }
    currentAddress = nil
  }

  // DNS-SD reports changes. Recheck the address before the Engine hint expires.
  private func scheduleRefresh(_ ttl: UInt32) {
    refresh?.cancel()
    let work = DispatchWorkItem { [weak self] in
      guard let self, let host = self.currentHost else { return }
      self.lookup(host)
    }
    refresh = work
    run.queue.asyncAfter(deadline: .now() + .milliseconds(Int(min(ttl, 120)) * 500), execute: work)
  }

  func stop() {
    refresh?.cancel()
    refresh = nil
    currentHost = nil
    if let ref = address { DNSServiceRefDeallocate(ref) }
    if let ref = resolver { DNSServiceRefDeallocate(ref) }
    address = nil
    resolver = nil
  }
}
