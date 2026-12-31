import CommonCrypto
import Foundation
import MetricKit

extension MetricKitSubscriber {
  static func sanitizePayload(_ payload: MXMetricPayload, entryGen: UInt64) -> PendingReport? {
    var out: [String: Any] = [:]
    collectResources(payload, into: &out)
    collectActivity(payload, into: &out)
    collectHangs(payload, into: &out)
    guard !out.isEmpty else { return nil }
    let beginMs = Int64((payload.timeStampBegin.timeIntervalSince1970 * 1000.0).rounded())
    let endMs = Int64((payload.timeStampEnd.timeIntervalSince1970 * 1000.0).rounded())
    var appVersion = ""
    var multiVersion = false
    if let obj = (payload as Any) as? NSObject {
      if obj.responds(to: NSSelectorFromString("latestApplicationVersion")),
         let version = obj.value(forKey: "latestApplicationVersion") as? String {
        appVersion = version
      }
      if obj.responds(to: NSSelectorFromString("includesMultipleApplicationVersions")),
         let multiple = obj.value(forKey: "includesMultipleApplicationVersions") as? Bool {
        multiVersion = multiple
      }
    }
    let key = canonicalHash(
      beginMs: beginMs, endMs: endMs, appVersion: appVersion, multiVersion: multiVersion, out: out)
    return PendingReport(key: key, entryGen: entryGen, report: out)
  }

  private static func collectResources(_ payload: MXMetricPayload, into out: inout [String: Any]) {
    if let cpu = payload.cpuMetrics {
      let sec = cpu.cumulativeCPUTime.converted(to: .seconds).value
      if sec.isFinite && sec >= 0 {
        out["cpu_seconds"] = sec
      }
    }
    if let net = payload.networkTransferMetrics {
      let wifiTx = Int64(max(0, net.cumulativeWifiUpload.converted(to: .bytes).value.rounded()))
      let wifiRx = Int64(max(0, net.cumulativeWifiDownload.converted(to: .bytes).value.rounded()))
      let cellTx = Int64(max(0, net.cumulativeCellularUpload.converted(to: .bytes).value.rounded()))
      let cellRx = Int64(max(0, net.cumulativeCellularDownload.converted(to: .bytes).value.rounded()))
      out["wifi_tx_bytes"] = wifiTx
      out["wifi_rx_bytes"] = wifiRx
      out["cellular_tx_bytes"] = cellTx
      out["cellular_rx_bytes"] = cellRx
    }
    if let mem = payload.memoryMetrics {
      let peak = UInt64(max(0, mem.peakMemoryUsage.converted(to: .bytes).value.rounded()))
      if peak > 0 {
        out["peak_memory_bytes"] = peak
      }
    }
  }

  private static func collectActivity(_ payload: MXMetricPayload, into out: inout [String: Any]) {
    if let appTime = payload.applicationTimeMetrics {
      let foreground = appTime.cumulativeForegroundTime.converted(to: .seconds).value
      let background = appTime.cumulativeBackgroundTime.converted(to: .seconds).value
      if foreground.isFinite && foreground >= 0 {
        out["foreground_seconds"] = foreground
      }
      if background.isFinite && background >= 0 {
        out["background_seconds"] = background
      }
    }
    if #available(iOS 14.0, *), let anim = payload.animationMetrics {
      let ratio = anim.scrollHitchTimeRatio.value
      if ratio.isFinite && ratio >= 0 {
        out["scroll_hitch_time_ratio_ms_per_sec"] = ratio
      }
    }
  }

  private static func collectHangs(_ payload: MXMetricPayload, into out: inout [String: Any]) {
    if let resp = payload.applicationResponsivenessMetrics {
      let enumerator = resp.histogrammedApplicationHangTime.bucketEnumerator
      var totalCount: Int64 = 0
      var buckets: [(endMs: Double, count: Int64)] = []
      while let bucket = enumerator.nextObject() as? MXHistogramBucket<UnitDuration> {
        let count = Int64(bucket.bucketCount)
        guard count > 0 else { continue }
        let endMs = bucket.bucketEnd.converted(to: .milliseconds).value
        guard endMs.isFinite && endMs >= 0 else { continue }
        totalCount += count
        buckets.append((endMs: endMs, count: count))
      }
      if totalCount > 0 {
        out["app_hang_count"] = totalCount
        buckets.sort { $0.endMs < $1.endMs }
        let target = Int64(ceil(Double(totalCount) * 0.95))
        var seen: Int64 = 0
        for bucket in buckets {
          seen += bucket.count
          if seen >= target {
            out["app_hang_p95_ms"] = (bucket.endMs * 100.0).rounded() / 100.0
            break
          }
        }
      }
    }
  }

  static func canonicalHash(
    beginMs: Int64, endMs: Int64, appVersion: String, multiVersion: Bool, out: [String: Any]
  ) -> String {
    let parts = out.keys.sorted().map { field -> String in
      if let doubleValue = out[field] as? Double {
        return "\(field)=d:\(doubleValue.bitPattern)"
      }
      if let number = out[field] as? NSNumber {
        let typeChar = String(cString: number.objCType)
        if typeChar == "d" || typeChar == "f" {
          return "\(field)=d:\(number.doubleValue.bitPattern)"
        }
        return "\(field)=i:\(number.int64Value)"
      }
      return "\(field)=\(String(describing: out[field]))"
    }.joined(separator: "&")
    let raw = "v1|\(beginMs)|\(endMs)|\(appVersion)|\(multiVersion ? "1" : "0")|\(parts)"
    return sha256Hex(raw)
  }

  private static func sha256Hex(_ input: String) -> String {
    let data = Data(input.utf8)
    var digest = [UInt8](repeating: 0, count: Int(CC_SHA256_DIGEST_LENGTH))
    data.withUnsafeBytes { buf in
      _ = CC_SHA256(buf.baseAddress, CC_LONG(data.count), &digest)
    }
    return digest.map { String(format: "%02x", $0) }.joined()
  }
}
