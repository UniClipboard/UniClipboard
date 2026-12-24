// Standalone SwiftUI design preview for an iOS 17+ Share Extension.
// Only synthetic data. Keep this file out of application and extension targets.
import SwiftUI

struct NativeShareSheetPreview: View {
    enum Phase: Equatable {
        case pick, sending(Double), confirming, finished
        var active: Bool {
            switch self {
            case .sending, .confirming: true
            default: false
            }
        }
    }

    enum Result { case received, stored, failed, uncertain }
    private enum Prompt: String, Identifiable {
        case stop, handoff, history
        var id: String { rawValue }
    }

    // Transfer progress is read-only. Keep it legible when interaction is disabled.
    private struct PressStyle: ButtonStyle {
        func makeBody(configuration: Configuration) -> some View {
            configuration.label.opacity(configuration.isPressed ? 0.72 : 1)
        }
    }

    private let names = ["MacBook Pro", "iPad mini", "工作电脑", "Pixel 9"]
    private let symbols = ["laptopcomputer", "ipad", "desktopcomputer", "iphone"]
    private let routes = ["已连接", "已连接", "可通过中转发送", "未连接"]
    @Environment(\.colorScheme) private var scheme
    @Environment(\.dynamicTypeSize) private var textSize
    @Environment(\.dismiss) private var dismiss
    @State private var selection: Set<Int>
    @State private var phase: Phase
    @State private var outcomes: [Int: Result]
    @State private var prompt: Prompt?
    @State private var transfer: Task<Void, Never>?

    init(selection: Set<Int> = [], phase: Phase = .pick, outcomes: [Int: Result] = [:]) {
        _selection = State(initialValue: selection)
        _phase = State(initialValue: phase)
        _outcomes = State(initialValue: outcomes)
    }

    private var dark: Bool { scheme == .dark }
    private var ink: Color { dark ? Color(white: 0.95) : Color(white: 0.09) }
    private var card: Color { dark ? Color(white: 0.175) : .white }
    private var surface: Color { dark ? Color(white: 0.11) : Color(red: 0.949, green: 0.949, blue: 0.969) }
    private var failed: Set<Int> { Set(outcomes.filter { $0.value == .failed }.keys) }
    private var large: Bool { textSize >= .xxLarge }

    var body: some View {
        GeometryReader { size in
            let small = size.size.height < 580
            VStack(spacing: 0) {
                header.padding(.vertical, small ? 8 : 14)
                ScrollView {
                    preview
                    HStack {
                        Text(phase == .pick ? "选择设备" : "接收设备").fontWeight(.semibold)
                        Spacer()
                        Text(selection.isEmpty ? "可多选" : "已选 \(selection.count) 台")
                    }
                    .font(.footnote).foregroundStyle(.secondary)
                    .padding(.horizontal, 4).frame(minHeight: small ? 34 : 43)
                    let gap: CGFloat = small ? 9 : 12
                    LazyVGrid(columns: Array(repeating: GridItem(.flexible(), spacing: gap),
                                             count: large ? 1 : 2), spacing: gap) {
                        ForEach(names.indices, id: \.self) { index in
                            tile(index, small: small)
                        }
                    }
                }
                .scrollIndicators(.hidden)
                .scrollBounceBehavior(.basedOnSize)
                Text(summary).font(.footnote).foregroundStyle(summaryColor)
                    .multilineTextAlignment(.center).frame(minHeight: small ? 36 : 44)
                action.padding(.bottom, small ? 8 : 14)
            }
            .padding(.horizontal, small ? 12 : 16)
        }
        .foregroundStyle(ink)
        .background(surface.ignoresSafeArea())
        .buttonStyle(PressStyle())
        .interactiveDismissDisabled(phase.active)
        .onDisappear { transfer?.cancel() }
        #if os(iOS)
        .onChange(of: phase) { _, next in
            if next == .confirming || next == .finished {
                AccessibilityNotification.Announcement(summary).post()
            }
        }
        #endif
        .alert(item: $prompt) { item in
            switch item {
            case .stop:
                Alert(title: Text("停止发送？"), message: Text("已收到的内容无法撤回。"),
                      primaryButton: .destructive(Text("停止发送")) {
                          guard phase.active else { return }
                          transfer?.cancel()
                          for i in selection where outcomes[i] == nil { outcomes[i] = .uncertain }
                          phase = .finished
                      }, secondaryButton: .cancel(Text("继续等待")))
            case .handoff:
                Alert(title: Text("在 Unic 中继续？"), message: Text("保留本次分享后，请手动打开 Unic 选择设备。不会自动发送。"),
                      primaryButton: .default(Text("保留并完成")) { dismiss() },
                      secondaryButton: .cancel(Text("留在此处")))
            case .history:
                Alert(title: Text("在 Unic 中查看"), message: Text("请打开 Unic 查看历史记录。不会重复发送。"),
                      primaryButton: .default(Text("完成")) { dismiss() },
                      secondaryButton: .cancel(Text("留在此处")))
            }
        }
    }

    private var header: some View {
        ZStack {
            Text("发送到").font(.headline).lineLimit(1).minimumScaleFactor(0.8)
                .padding(.horizontal, 86)
                .accessibilityAddTraits(.isHeader)
            HStack {
                Button { prompt = phase == .finished ? .history : .handoff } label: {
                    HStack(spacing: 5) {
                        Text("Unic").font(.system(size: 15, weight: .semibold))
                        Image(systemName: "arrow.up.right").font(.system(size: 13, weight: .semibold))
                    }
                    .frame(width: 82, height: 44).background(card, in: Capsule())
                }
                .accessibilityLabel(phase == .finished ? "在 Unic 中查看" : "在 Unic 中继续")
                .disabled(phase.active)
                .opacity(phase.active ? 0.45 : 1)
                Spacer()
                Button { if phase.active { prompt = .stop } else { dismiss() } } label: {
                    Image(systemName: "xmark").font(.system(size: 16, weight: .semibold))
                        .frame(width: 44, height: 44).background(card, in: Circle())
                }
                .accessibilityLabel(phase.active ? "停止发送" : "关闭")
            }
        }
    }

    private var preview: some View {
        HStack(spacing: 12) {
            Image(systemName: "doc.richtext.fill").font(.system(size: 23)).foregroundStyle(.orange)
                .frame(width: 44, height: 44).background(.orange.opacity(0.13), in: RoundedRectangle(cornerRadius: 10))
            VStack(alignment: .leading, spacing: 2) {
                Text("徒步路线与营地指南.pdf").font(.subheadline.weight(.semibold)).truncationMode(.middle)
                Text("PDF 文档 · 6.1 MB").font(.footnote).foregroundStyle(.secondary)
            }.lineLimit(1)
            Spacer(minLength: 0)
        }.padding(12).background(card, in: RoundedRectangle(cornerRadius: 18))
    }

    private func tile(_ i: Int, small: Bool) -> some View {
        let chosen = selection.contains(i)
        let result = outcomes[i]
        let active = chosen && phase.active && result == nil
        let tint: Color = switch result {
        case .received: dark ? .green : Color(red: 0.09, green: 0.47, blue: 0.23)
        case .failed: dark ? .red : Color(red: 0.74, green: 0.16, blue: 0.12)
        case .uncertain: dark ? .orange : Color(red: 0.59, green: 0.33, blue: 0)
        case .stored: info
        case nil: active ? info : ink
        }
        let status = statusText(i)
        let shape = RoundedRectangle(cornerRadius: 18)
        let size: CGFloat = small ? 56 : 68
        let row = large ? AnyLayout(HStackLayout(spacing: 14)) : AnyLayout(VStackLayout(spacing: 6))
        return Button {
            if !selection.insert(i).inserted { selection.remove(i) }
        } label: {
            row {
                ZStack {
                    Circle().strokeBorder(.secondary.opacity(0.2), lineWidth: 2.5)
                    if active || result != nil {
                        let portion = if case .sending(let value) = phase, active { value } else { 1.0 }
                        Circle().trim(from: 0, to: portion)
                            .stroke(tint, style: StrokeStyle(lineWidth: 2.5, lineCap: .round))
                            .padding(1.25).rotationEffect(.degrees(-90))
                    }
                    Circle().fill(.secondary.opacity(0.09)).padding(7)
                    SampleCat(index: i).frame(width: 36, height: 33)
                }
                .frame(width: size, height: size)
                .overlay(alignment: .bottomTrailing) {
                    let glyph = switch result {
                    case .received: "checkmark.circle.fill"
                    case .failed: "exclamationmark.circle.fill"
                    case .uncertain: "questionmark.circle.fill"
                    case .stored: "cloud.fill"
                    case nil: symbols[i]
                    }
                    Image(systemName: glyph).font(.system(size: result == nil ? 12 : 16, weight: .semibold))
                        .foregroundStyle(result == nil ? Color.secondary : tint)
                        .frame(width: 21, height: 21).background(card, in: Circle()).padding(3)
                }
                VStack(alignment: large ? .leading : .center, spacing: 3) {
                    Text(names[i]).font(.subheadline.weight(.semibold)).lineLimit(1)
                    Text(status).font(.footnote).foregroundStyle(active || result != nil ? tint : .secondary)
                        .lineLimit(large ? 2 : 1).monospacedDigit()
                }
                if large { Spacer(minLength: 24) }
            }
            .padding(.horizontal, 8)
            .frame(maxWidth: .infinity, minHeight: large ? 100 : small ? 123 : 149)
            .background(card, in: shape)
            .overlay { shape.strokeBorder(tint.opacity(chosen ? 1 : 0), lineWidth: 1.5) }
            .overlay(alignment: .topLeading) {
                if !large && !active && result == nil {
                    Circle().fill([Color.green, .green, .blue, .gray][i])
                        .frame(width: 7, height: 7).padding(14)
                }
            }
            .overlay(alignment: .topTrailing) {
                if chosen && phase == .pick {
                    Image(systemName: "checkmark.circle.fill").font(.system(size: 21)).padding(10)
                }
            }
            .opacity(chosen || phase == .pick ? 1 : 0.62)
            .contentShape(shape)
        }
        .disabled(phase != .pick)
        .accessibilityLabel(names[i]).accessibilityValue(status)
        .accessibilityAddTraits(chosen ? .isSelected : [])
    }

    private func statusText(_ i: Int) -> String {
        switch outcomes[i] {
        case .received: return "设备已收到"
        case .stored: return "已暂存中转"
        case .failed: return "发送失败"
        case .uncertain: return "结果未确认"
        case nil: break
        }
        guard selection.contains(i) else { return routes[i] }
        switch phase {
        case .sending(let value): return "发送中 \(Int(value * 100))%"
        case .confirming: return "等待设备确认"
        default: return routes[i]
        }
    }

    private var info: Color { dark ? .cyan : Color(red: 0, green: 0.40, blue: 0.84) }

    private var summaryColor: Color {
        guard phase == .finished else { return .secondary }
        if outcomes.values.contains(.uncertain) { return .secondary }
        if !failed.isEmpty { return dark ? .red : Color(red: 0.74, green: 0.16, blue: 0.12) }
        if outcomes.values.contains(.stored) { return info }
        return dark ? .green : Color(red: 0.09, green: 0.47, blue: 0.23)
    }

    private var summary: String {
        if phase == .pick {
            if selection.contains(3) { return "发送时将尝试连接 Pixel 9。" }
            if selection.contains(2) { return "可通过中转发送，设备上线后可接收。" }
            return selection.isEmpty ? "请先选择接收设备" : "仅发送到所选设备"
        }
        if phase == .confirming { return "正在等待接收回执" }
        if phase.active { return "请保持此面板打开" }
        let received = outcomes.values.filter { $0 == .received }.count
        let stored = outcomes.values.filter { $0 == .stored }.count
        if outcomes.values.contains(.uncertain) { return "结果未确认，请先在接收设备上核对。" }
        if !failed.isEmpty {
            if received + stored == 0 { return "连接中断，请检查网络后重试。" }
            var messages: [String] = []
            if received > 0 { messages.append("\(received) 台已收到") }
            if stored > 0 { messages.append("\(stored) 台已暂存中转") }
            messages.append("\(failed.count) 台发送失败")
            return messages.joined(separator: "，")
        }
        if stored > 0 { return received > 0 ? "\(received) 台已收到，其余已暂存中转。" : "已暂存中转，设备上线后可接收。" }
        if received == 1, let target = selection.first { return names[target] + " 已收到" }
        return "\(received) 台设备均已收到"
    }

    private var label: String {
        switch phase {
        case .pick:
            if selection.count == 1, let i = selection.first { return "发送到 " + names[i] }
            return selection.isEmpty ? "发送" : "发送到 \(selection.count) 台设备"
        case .sending(let value): return "正在发送 · \(Int(value * 100))%"
        case .confirming: return "等待确认…"
        case .finished: return failed.isEmpty ? "完成" : "重试失败的 \(failed.count) 台"
        }
    }

    private var action: some View {
        Button {
            if phase == .finished && failed.isEmpty { dismiss() }
            else { simulateSend() }
        } label: {
            HStack(spacing: 8) {
                if phase == .pick { Image(systemName: "paperplane") }
                if phase.active {
                    ProgressView().controlSize(.small).tint(card)
                        .environment(\.colorScheme, dark ? .light : .dark)
                        .accessibilityHidden(true)
                }
                ViewThatFits(in: .horizontal) {
                    Text(label).lineLimit(1).fixedSize()
                    Text(phase == .pick ? "发送 (\(selection.count))" : label)
                }
            }
            .font(.headline).monospacedDigit().padding(.horizontal, 12)
            .frame(maxWidth: .infinity, minHeight: 52)
            .foregroundStyle(card).background(ink, in: Capsule())
            .opacity(selection.isEmpty ? 0.38 : 1)
        }
        .disabled(selection.isEmpty || phase.active)
        .accessibilityLabel(label)
    }

    // Preview timing only. Live progress and delivery must come from Engine.
    private func simulateSend() {
        let retry = phase == .finished
        let targets = retry ? failed : selection
        guard !phase.active, !targets.isEmpty else { return }
        for i in targets { outcomes[i] = nil }
        phase = .sending(0)
        transfer = Task {
            do {
                for tick in 1...20 {
                    try await Task.sleep(for: .milliseconds(110))
                    phase = .sending(Double(tick) / 20)
                }
                phase = .confirming
                try await Task.sleep(for: .seconds(1))
                for i in targets {
                    outcomes[i] = i == 2 ? .stored : i == 3 && !retry ? .failed : .received
                }
                prompt = nil
                phase = .finished
            } catch { return }
        }
    }
}

// These four fixtures use the same pixel samples as the interactive prototype.
private struct SampleCat: View {
    let index: Int
    private static let palette: [Character: Color] = [
        "c": Color(red: 232/255, green: 164/255, blue: 92/255),
        "d": Color(red: 201/255, green: 128/255, blue: 58/255),
        "i": Color(red: 42/255, green: 35/255, blue: 48/255),
        "p": Color(red: 244/255, green: 166/255, blue: 183/255),
        "w": Color(red: 255/255, green: 255/255, blue: 255/255),
        "y": Color(red: 245/255, green: 197/255, blue: 24/255),
        "r": Color(red: 229/255, green: 72/255, blue: 77/255),
        "b": Color(red: 62/255, green: 123/255, blue: 250/255),
        "v": Color(red: 142/255, green: 78/255, blue: 198/255),
        "k": Color(red: 79/255, green: 74/255, blue: 86/255),
        "l": Color(red: 57/255, green: 52/255, blue: 63/255),
        "q": Color(red: 217/255, green: 214/255, blue: 210/255),
        "s": Color(red: 185/255, green: 189/255, blue: 200/255),
        "t": Color(red: 119/255, green: 126/255, blue: 139/255),
        "a": Color(red: 238/255, green: 214/255, blue: 174/255),
        "h": Color(red: 176/255, green: 139/255, blue: 99/255),
        "n": Color(red: 107/255, green: 74/255, blue: 60/255),
    ]
    private static let samples = [
        """
        ....c..........c....
        ....cc........cc....
        ....cpc......cpc....
        ....cpcc....ccpc....
        ....ccddddddddcc....
        ....ccddddddddcccc..
        ....ccwiccccwicccc..
        ....cciicccciicccc..
        ....cciicppciicccc..
        ....cccicccciccccc..
        ....cccciiiicccccc..
        ....cccccccccccccc..
        .....crrrrrrrrc.cc..
        .....ccccwycccc.cc..
        .....ddddyydddd.cc..
        .....ccccccccccccc..
        .....ddddddddddccc..
        .....dddddddddd.....
        """,
        """
        .....ww......ww.....
        ....wwww....wwww....
        ....wppw....wppw....
        ....wwww....wwww....
        ....kkkkkwwccccc....
        ....kkkkkwwccccc....
        ....kkiwkwwiccic....
        ....kkwwkwwciicc....
        ....kkwwkppccccc....
        ....wwwiwwwwiwww....
        ....wwwwiiiiwwww....
        ....wwwwwppwwwwwwwww
        .....ccvvrrvvww.wwww
        .....ccvvrrvvww...ww
        .....ccccwwkkkk...ww
        .....ccccwwkkkkwwwww
        .....ccccwwkkkkwwww.
        .....ccccqqkkkk.....
        """,
        """
        ....................
        ..nnn..........nnn..
        ..nnnpnn....nnpnnn..
        ....nnnn....nnnn....
        ....aaaaaaaaaaaa....
        ....annnnnnnnnna....
        ....aniwnnnniwna....
        ....anwwnnnnwwna....
        ....anwwnppnwwna....
        ....annwnnnnwnna....
        ....annnwwwwnnna....
        ....annnnnnnnnna....
        .....bbbbbbbbbb.....
        .....bbbbbbbbbb.....
        .....aaaaaaabbannnnn
        .....aaaaaaabbannnnn
        .....nnnnnnnbbn.....
        .....nnnnnnnnnn.....
        """,
        """
        ....k.k......k.k....
        ....kkkk....kkkk....
        ....kppk....kppk....
        ....kkkk....kkkk....
        ....kkkkkkkkkkkk....
        ....kkkkkkkkkkkk....
        ....kkkkkkkkkkkk....
        ....kwwwwkkwwwwk....
        ....kkkkkppkkkkk....
        ....wwwwwwwwwwww....
        ....wwwwiiiiwwww....
        ....wwwwwwwwwwww....
        .....kkkkkkkkkk.....
        .....kkkkkkkkkk.....
        .....kwwwwwwwwk.....
        .....kwwwwwwwwkkk...
        .....kwwwwwwwwkkk...
        .....llllllllll.....
        """,
    ]

    var body: some View {
        Canvas { context, size in
            let cell = min(size.width / 20, size.height / 18)
            for (y, row) in Self.samples[index].split(separator: "\n").enumerated() {
                for (x, symbol) in row.enumerated() {
                    if let color = Self.palette[symbol] {
                        let box = CGRect(x: CGFloat(x) * cell, y: CGFloat(y) * cell, width: cell, height: cell)
                        context.fill(Path(box), with: .color(color), style: FillStyle(antialiased: false))
                    }
                }
            }
        }
        .accessibilityHidden(true)
    }
}

#if DEBUG && os(iOS)
#Preview("分享扩展") {
    @Previewable @State var present = true
    Button("再次分享") { present = true }
        .sheet(isPresented: $present) {
            NativeShareSheetPreview()
                .presentationDetents([.height(610), .large])
                .presentationDragIndicator(.visible)
        }
}
#Preview("部分失败") {
    NativeShareSheetPreview(selection: [0, 1], phase: .finished, outcomes: [0: .received, 1: .failed])
        .preferredColorScheme(.dark)
}
#endif
