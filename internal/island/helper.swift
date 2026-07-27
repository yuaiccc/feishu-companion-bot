import AppKit
import SwiftUI

private struct IslandState: Codable, Equatable {
    var id: String = ""
    var phase: String = "received"
    var title: String = "飞书机器人"
    var detail: String = ""
    var visible: Bool = false
}

private struct IncomingMessage: Codable {
    let type: String
    let state: IslandState?
}

private final class IslandModel: ObservableObject {
    @Published var state = IslandState()
}

private struct ActivityIndicator: View {
    let phase: String

    var body: some View {
        Group {
            switch phase {
            case "completed":
                Image(systemName: "checkmark.circle.fill")
                    .foregroundStyle(Color(red: 0.35, green: 0.92, blue: 0.55))
            case "error":
                Image(systemName: "exclamationmark.triangle.fill")
                    .foregroundStyle(Color(red: 1.0, green: 0.38, blue: 0.35))
            case "memory":
                Image(systemName: "brain.head.profile")
                    .foregroundStyle(Color(red: 0.64, green: 0.51, blue: 1.0))
            case "tool":
                Image(systemName: "wrench.and.screwdriver.fill")
                    .foregroundStyle(Color(red: 0.35, green: 0.72, blue: 1.0))
            default:
                ProgressView()
                    .progressViewStyle(.circular)
                    .controlSize(.small)
                    .tint(Color(red: 1.0, green: 0.66, blue: 0.2))
            }
        }
        .font(.system(size: 17, weight: .semibold))
        .frame(width: 24, height: 24)
    }
}

private struct IslandView: View {
    @ObservedObject var model: IslandModel
    let hasHardwareNotch: Bool
    let notchTopInset: CGFloat

    var body: some View {
        VStack(spacing: 0) {
            if hasHardwareNotch {
                Color.black.frame(height: max(20, notchTopInset))
            }
            HStack(spacing: 11) {
                ActivityIndicator(phase: model.state.phase)
                VStack(alignment: .leading, spacing: 2) {
                    Text(model.state.title)
                        .font(.system(size: 13, weight: .semibold))
                        .foregroundStyle(.white)
                        .lineLimit(1)
                    if !model.state.detail.isEmpty {
                        Text(model.state.detail)
                            .font(.system(size: 11, weight: .regular))
                            .foregroundStyle(Color.white.opacity(0.68))
                            .lineLimit(1)
                    }
                }
                Spacer(minLength: 8)
                Text(statusText)
                    .font(.system(size: 10, weight: .medium))
                    .foregroundStyle(Color.white.opacity(0.52))
            }
            .padding(.horizontal, 17)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .background(
            UnevenRoundedRectangle(
                topLeadingRadius: hasHardwareNotch ? 0 : 18,
                bottomLeadingRadius: 18,
                bottomTrailingRadius: 18,
                topTrailingRadius: hasHardwareNotch ? 0 : 18
            )
            .fill(Color.black.opacity(0.96))
        )
        .overlay(
            UnevenRoundedRectangle(
                topLeadingRadius: hasHardwareNotch ? 0 : 18,
                bottomLeadingRadius: 18,
                bottomTrailingRadius: 18,
                topTrailingRadius: hasHardwareNotch ? 0 : 18
            )
            .stroke(Color.white.opacity(0.09), lineWidth: 0.6)
        )
        .shadow(color: Color.black.opacity(0.32), radius: 15, y: 7)
    }

    private var statusText: String {
        switch model.state.phase {
        case "received": return "收到"
        case "planning": return "理解中"
        case "memory": return "记忆"
        case "tool": return "工具"
        case "generating": return "生成中"
        case "completed": return "完成"
        case "error": return "失败"
        default: return ""
        }
    }
}

private final class IslandPanel: NSPanel {
    override var canBecomeKey: Bool { false }
    override var canBecomeMain: Bool { false }
}

private final class IslandController {
    private let model = IslandModel()
    private var panel: IslandPanel?
    private var hideGeneration = 0

    func apply(_ state: IslandState) {
        hideGeneration += 1
        let generation = hideGeneration
        model.state = state

        guard state.visible else {
            panel?.orderOut(nil)
            return
        }
        show()
        let delay: TimeInterval?
        switch state.phase {
        case "completed": delay = 3
        case "error": delay = 6
        default: delay = nil
        }
        if let delay {
            DispatchQueue.main.asyncAfter(deadline: .now() + delay) { [weak self] in
                guard let self, self.hideGeneration == generation else { return }
                self.panel?.orderOut(nil)
            }
        }
    }

    func close() {
        hideGeneration += 1
        panel?.orderOut(nil)
        panel?.close()
        panel = nil
    }

    private func show() {
        guard let screen = preferredScreen() else { return }
        let metrics = screenMetrics(screen)
        let size = NSSize(
            width: metrics.hasNotch ? max(390, metrics.notchWidth + 180) : 340,
            height: metrics.hasNotch ? max(70, metrics.topInset + 46) : 58
        )
        let x = screen.frame.midX - size.width / 2
        let y = screen.frame.maxY - size.height - (metrics.hasNotch ? 0 : 8)
        let frame = NSRect(origin: NSPoint(x: x, y: y), size: size)

        if panel == nil {
            let next = IslandPanel(
                contentRect: frame,
                styleMask: [.borderless, .nonactivatingPanel],
                backing: .buffered,
                defer: false
            )
            next.isOpaque = false
            next.backgroundColor = .clear
            next.hasShadow = false
            next.level = NSWindow.Level(rawValue: Int(CGWindowLevelForKey(.statusWindow)) + 2)
            next.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .stationary, .ignoresCycle]
            next.isReleasedWhenClosed = false
            next.hidesOnDeactivate = false
            next.ignoresMouseEvents = true
            panel = next
        }

        panel?.setFrame(frame, display: true)
        panel?.contentView = NSHostingView(rootView: IslandView(
            model: model,
            hasHardwareNotch: metrics.hasNotch,
            notchTopInset: metrics.topInset
        ))
        panel?.orderFrontRegardless()
    }

    private func preferredScreen() -> NSScreen? {
        NSScreen.screens.first(where: hasNotch) ?? NSScreen.main ?? NSScreen.screens.first
    }

    private func hasNotch(_ screen: NSScreen) -> Bool {
        if #available(macOS 12.0, *) {
            return screen.auxiliaryTopLeftArea != nil || screen.auxiliaryTopRightArea != nil
        }
        return false
    }

    private func screenMetrics(_ screen: NSScreen) -> (hasNotch: Bool, notchWidth: CGFloat, topInset: CGFloat) {
        let hardwareNotch = hasNotch(screen)
        guard #available(macOS 12.0, *), hardwareNotch else {
            return (false, 0, 0)
        }
        let leftWidth = screen.auxiliaryTopLeftArea?.width ?? 0
        let rightWidth = screen.auxiliaryTopRightArea?.width ?? 0
        let notchWidth = max(1, screen.frame.width - leftWidth - rightWidth)
        return (true, notchWidth, max(24, screen.safeAreaInsets.top))
    }
}

private final class AppDelegate: NSObject, NSApplicationDelegate {
    private let controller = IslandController()
    private let decoder = JSONDecoder()

    func applicationDidFinishLaunching(_ notification: Notification) {
        emit(["type": "ready"])
        DispatchQueue.global(qos: .userInitiated).async { [weak self] in
            while let line = readLine() {
                self?.handle(line)
            }
            DispatchQueue.main.async {
                NSApp.terminate(nil)
            }
        }
    }

    func applicationWillTerminate(_ notification: Notification) {
        controller.close()
    }

    private func handle(_ line: String) {
        guard let data = line.data(using: .utf8) else { return }
        do {
            let message = try decoder.decode(IncomingMessage.self, from: data)
            if message.type == "shutdown" {
                DispatchQueue.main.async { [controller] in
                    controller.close()
                    NSApp.terminate(nil)
                }
                return
            }
            guard message.type == "update", let state = message.state else { return }
            DispatchQueue.main.async { [controller] in
                controller.apply(state)
            }
        } catch {
            emit(["type": "error", "message": "invalid update"])
        }
    }
}

private func emit(_ payload: [String: String]) {
    guard let data = try? JSONSerialization.data(withJSONObject: payload, options: [.sortedKeys]) else {
        return
    }
    FileHandle.standardOutput.write(data)
    FileHandle.standardOutput.write(Data([0x0a]))
    fflush(stdout)
}

let app = NSApplication.shared
private let delegate = AppDelegate()
app.delegate = delegate
app.setActivationPolicy(.accessory)
app.run()
