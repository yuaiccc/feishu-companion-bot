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
            case "pending":
                Image(systemName: "bubble.left.and.exclamationmark.fill")
                    .foregroundStyle(Color(red: 1.0, green: 0.66, blue: 0.2))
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
    let notchWidth: CGFloat

    var body: some View {
        ZStack(alignment: .top) {
            if model.state.visible {
                islandContent
                    .transition(
                        .asymmetric(
                            insertion: .move(edge: .top)
                                .combined(with: .opacity)
                                .combined(with: .scale(scale: 0.86, anchor: .top)),
                            removal: .opacity
                                .combined(with: .scale(scale: 0.94, anchor: .top))
                        )
                    )
            }
        }
        .animation(
            .interpolatingSpring(
                mass: 0.72,
                stiffness: 245,
                damping: 21,
                initialVelocity: 4.5
            ),
            value: model.state.visible
        )
    }

    private var islandContent: some View {
        HStack(spacing: 8) {
            HStack(spacing: 7) {
                ActivityIndicator(phase: model.state.phase)
                Text(model.state.title)
                    .font(.system(size: 11, weight: .semibold))
                    .foregroundStyle(.white)
                    .lineLimit(1)
            }
            .frame(maxWidth: .infinity, alignment: hasHardwareNotch ? .trailing : .leading)

            if hasHardwareNotch {
                Color.clear
                    .frame(width: notchWidth)
            }

            HStack(spacing: 6) {
                if !model.state.detail.isEmpty {
                    Text(model.state.detail)
                        .font(.system(size: 10, weight: .regular))
                        .foregroundStyle(Color.white.opacity(0.72))
                        .lineLimit(1)
                }
                Text(statusText)
                    .font(.system(size: 9, weight: .medium))
                    .foregroundStyle(Color.white.opacity(0.52))
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.horizontal, 10)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(
            UnevenRoundedRectangle(
                topLeadingRadius: 0,
                bottomLeadingRadius: 11,
                bottomTrailingRadius: 11,
                topTrailingRadius: 0
            )
            .fill(Color.black.opacity(0.97))
        )
        .overlay(
            UnevenRoundedRectangle(
                topLeadingRadius: 0,
                bottomLeadingRadius: 11,
                bottomTrailingRadius: 11,
                topTrailingRadius: 0
            )
            .stroke(Color.white.opacity(0.09), lineWidth: 0.6)
        )
        .shadow(color: Color.black.opacity(0.22), radius: 5, y: 1)
    }

    private var statusText: String {
        switch model.state.phase {
        case "received": return "收到"
        case "planning": return "理解中"
        case "memory": return "记忆"
        case "tool": return "工具"
        case "generating": return "生成中"
        case "pending": return "待回复"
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
    private let removalAnimationDuration: TimeInterval = 0.42

    func apply(_ state: IslandState) {
        hideGeneration += 1
        let generation = hideGeneration

        guard state.visible else {
            guard state.id == model.state.id else { return }
            hide(state, generation: generation)
            return
        }
        show()
        DispatchQueue.main.async { [weak self] in
            self?.model.state = state
        }
        let delay: TimeInterval?
        switch state.phase {
        case "completed": delay = state.id == "bot-startup" ? 8 : 3
        case "error": delay = 6
        default: delay = nil
        }
        if let delay {
            DispatchQueue.main.asyncAfter(deadline: .now() + delay) { [weak self] in
                guard let self, self.hideGeneration == generation else { return }
                var hidden = self.model.state
                hidden.visible = false
                self.hide(hidden, generation: generation)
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
        let height = min(42, max(28, metrics.menuHeight))
        let size = NSSize(
            width: metrics.hasNotch
                ? min(screen.frame.width - 40, max(430, metrics.notchWidth + 320))
                : 340,
            height: height
        )
        let x = screen.frame.midX - size.width / 2
        let y = screen.frame.maxY - size.height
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
            notchWidth: metrics.notchWidth
        ))
        panel?.orderFrontRegardless()
    }

    private func hide(_ state: IslandState, generation: Int) {
        model.state = state
        DispatchQueue.main.asyncAfter(deadline: .now() + removalAnimationDuration) { [weak self] in
            guard let self, self.hideGeneration == generation else { return }
            self.panel?.orderOut(nil)
        }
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

    private func screenMetrics(_ screen: NSScreen) -> (hasNotch: Bool, notchWidth: CGFloat, menuHeight: CGFloat) {
        let hardwareNotch = hasNotch(screen)
        let visibleMenuHeight = max(0, screen.frame.maxY - screen.visibleFrame.maxY)
        let safeTop: CGFloat
        if #available(macOS 12.0, *) {
            safeTop = screen.safeAreaInsets.top
        } else {
            safeTop = 0
        }
        let menuHeight = max(24, max(visibleMenuHeight, safeTop))
        guard #available(macOS 12.0, *), hardwareNotch else {
            return (false, 0, menuHeight)
        }
        let leftWidth = screen.auxiliaryTopLeftArea?.width ?? 0
        let rightWidth = screen.auxiliaryTopRightArea?.width ?? 0
        let notchWidth = max(1, screen.frame.width - leftWidth - rightWidth)
        return (true, notchWidth, menuHeight)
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
                if state.id == "bot-startup" {
                    emit(["type": "displayed", "id": state.id])
                }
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
