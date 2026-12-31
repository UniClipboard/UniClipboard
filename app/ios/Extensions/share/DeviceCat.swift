import CryptoKit
import SwiftUI

// The same 20 × 18 pixel grid, palette and six feature bits as
// pairing/FingerprintCatSvg.tsx. Never put a peer fingerprint in accessibility.
struct DeviceCat: View {
  struct Features: Equatable {
    let ears, eyes, mouth, tail, accessory, coat: Int

    init(fingerprint: String?, id: String) {
      let hex = Array((fingerprint ?? "").filter { !$0.isWhitespace })
      var bytes = [UInt8]()
      if hex.count == 32 {
        bytes = stride(from: 0, to: 32, by: 2).compactMap { UInt8(String(hex[$0...($0+1)]), radix: 16) }
      }
      let input = bytes.count == 16
        ? Array("unic/fingerprint-cat/v1\0".utf8) + bytes
        : Array(("unic/local-device-avatar-cat/v1\0" + id).utf8)
      let digest = Array(SHA256.hash(data: Data(input)))
      let faceByte = Int(digest[0]), coatByte = Int(digest[1])
      ears = faceByte >> 6
      eyes = (faceByte >> 4) & 3
      mouth = (faceByte >> 2) & 3
      tail = faceByte & 3
      accessory = coatByte >> 6
      coat = ((coatByte >> 4) & 3) | ((coatByte & 8) >> 1)
    }
  }

  let features: Features

  var body: some View {
    Canvas { context, size in
      let traits = features
      let cell = min(size.width / 20, size.height / 18)
      func rect(_ column: Int, _ row: Int, _ width: Int, _ height: Int, _ rgb: Int) {
        let box = CGRect(
          x: CGFloat(column) * cell, y: CGFloat(row) * cell, width: CGFloat(width) * cell,
          height: CGFloat(height) * cell)
        let color = Color(red: Double(rgb >> 16)/255, green: Double(rgb >> 8 & 255)/255, blue: Double(rgb & 255)/255)
        context.fill(Path(box), with: .color(color), style: FillStyle(antialiased: false))
      }
      func pair(_ column: Int, _ row: Int, _ width: Int, _ height: Int, _ rgb: Int) {
        rect(column, row, width, height, rgb)
        rect(20-column-width, row, width, height, rgb)
      }
      let black = 0x4f4a56, orange = 0xe8a45c, white = 0xffffff, pink = 0xf4a6b7, ink = 0x2a2330
      let base = [black, orange, black, white, 0xb9bdc8, 0xeed6ae, black, 0xeed6ae][traits.coat]
      let shadow = [0x39343f, 0xc9803a, 0x39343f, 0xd9d6d2, 0x777e8b, 0xb08b63, 0x39343f, 0x6b4a3c][traits.coat]
      let tip = traits.coat == 7 ? shadow : base
      switch traits.tail {
      case 0: rect(16, 5, 2, 12, tip); rect(15, 15, 1, 2, tip)
      case 1: rect(15, 14, 5, 2, tip)
      case 2: rect(15, 15, 4, 2, tip); rect(18, 11, 2, 5, tip); rect(16, 11, 3, 2, tip)
      default: rect(15, 15, 2, 2, tip)
      }
      rect(5, 12, 10, 6, base)
      rect(5, 17, 10, 1, shadow)
      rect(4, 4, 12, 8, base)
      switch traits.ears {
      case 0:
        for row in 0...3 { pair(4, row, row+1, 1, tip) }
        pair(5, 2, 1, 2, pink)
      case 2:
        pair(4, 3, 4, 1, tip)
        pair(2, 2, 6, 1, tip)
        pair(2, 1, 3, 1, tip)
        pair(5, 2, 1, 1, pink)
      default:
        if traits.ears == 1 { pair(5, 0, 2, 1, tip) } else { pair(4, 0, 1, 1, tip); pair(6, 0, 1, 1, tip) }
        pair(4, 1, 4, 3, tip)
        pair(5, 2, 2, 1, pink)
      }
      switch traits.coat {
      case 1: rect(6, 4, 8, 2, shadow); rect(5, 14, 10, 1, shadow); rect(5, 16, 10, 1, shadow)
      case 2: rect(4, 9, 12, 3, white); rect(6, 14, 8, 3, white)
      case 3:
        rect(4, 4, 5, 5, black); rect(11, 14, 4, 4, black)
        rect(11, 4, 5, 5, orange); rect(5, 12, 4, 6, orange)
      case 4: pair(4, 4, 3, 2, shadow); pair(5, 14, 3, 2, shadow)
      case 6:
        rect(4, 4, 5, 2, orange); rect(13, 9, 3, 3, orange)
        rect(5, 12, 4, 6, orange); rect(12, 15, 3, 3, orange)
      case 7: rect(5, 5, 10, 7, shadow); rect(5, 16, 10, 1, shadow)
      default: break
      }
      let dark = [0, 6, 7].contains(traits.coat)
      for column in [6, 12] {
        let eye = dark || traits.coat == 2 || (column == 6 && traits.coat == 3) ? white : ink
        if traits.eyes == 1 {
          rect(column - 1, 7, 4, 1, eye)
        } else if traits.eyes == 2 || (traits.eyes == 3 && column == 12) {
          rect(column-1, 6, 1, 1, eye); rect(column, 7, 2, 1, eye); rect(column+2, 6, 1, 1, eye)
        } else {
          rect(column, 6, 2, 3, eye); rect(column, 6, 1, 1, eye == white ? ink : white)
        }
      }
      rect(9, 8, 2, 1, pink)
      let mouth = dark ? white : ink
      if traits.mouth == 1 { rect(8, 9, 4, 3, mouth) } else {
        if traits.mouth != 3 { pair(7, 9, 1, 1, mouth) }
        rect(8, 10, 4, 1, mouth)
      }
      if traits.mouth == 1 || traits.mouth == 2 { rect(9, 11, 2, 1, pink) }
      switch traits.accessory {
      case 1: rect(6, 12, 8, 1, 0xe5484d); rect(9, 13, 2, 2, 0xf5c518); rect(9, 13, 1, 1, white)
      case 2: rect(5, 12, 10, 2, 0x3e7bfa); rect(12, 14, 2, 3, 0x3e7bfa)
      case 3: pair(7, 12, 2, 2, 0x8e4ec6); rect(9, 12, 2, 2, 0xe5484d)
      default: break
      }
    }.accessibilityHidden(true)
  }
}
