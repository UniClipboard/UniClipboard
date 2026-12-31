import XCTest

final class SmoothnessBenchTests: XCTestCase {
    private var app: XCUIApplication!

    private var bundleId: String {
        ProcessInfo.processInfo.environment["UNIC_PERF_APP_ID"] ?? "app.uniclipboard.UniClipboard.dev"
    }

    private var iterationCount: Int {
        let raw = ProcessInfo.processInfo.environment["UNIC_PERF_ITERATIONS"] ?? "3"
        return max(1, min(10, Int(raw) ?? 3))
    }

    override func setUpWithError() throws {
        continueAfterFailure = false
        app = XCUIApplication(bundleIdentifier: bundleId)
        app.activate()
        XCTAssertTrue(
            app.wait(for: .runningForeground, timeout: 15),
            "Target app \(bundleId) did not reach foreground"
        )
        // Return to root tab if a previous test left a pushed page open.
        for _ in 0..<2 {
            let back = findBackButton()
            if back.exists && back.isHittable {
                back.tap()
                usleep(200_000)
            } else {
                break
            }
        }
        tapFirstMatchingTab(["剪贴板", "Clipboard", "Буфер обмена", "Área de transferência"])
        usleep(300_000)
    }

    /// 1. History list fast inertial scrolling (FlashList / Grid).
    func testHistoryScrollSmoothness() throws {
        let scrollTarget = findScrollableContainer()
        try XCTSkipUnless(
            scrollTarget != nil,
            "No scrollable History list found (ensure history items exist)"
        )
        let target = scrollTarget!

        let options = XCTMeasureOptions()
        options.iterationCount = iterationCount

        measure(metrics: [XCTOSSignpostMetric.scrollingAndDecelerationMetric], options: options) {
            for _ in 0..<5 {
                target.swipeUp(velocity: .fast)
                usleep(250_000)
            }
            for _ in 0..<5 {
                target.swipeDown(velocity: .fast)
                usleep(250_000)
            }
        }
    }

    /// 2. History item -> Detail page push/pop transitions.
    func testDetailPageTransitions() throws {
        let firstItem = findFirstHistoryItem()
        try XCTSkipUnless(
            firstItem != nil,
            "No history item available to benchmark detail transitions"
        )

        let options = XCTMeasureOptions()
        options.iterationCount = iterationCount

        measure(
            metrics: [
                XCTOSSignpostMetric.navigationTransitionMetric,
                XCTClockMetric(),
            ],
            options: options
        ) {
            for _ in 0..<3 {
                if let item = findFirstHistoryItem() {
                    item.tap()
                    let backBtn = findBackButton()
                    if backBtn.waitForExistence(timeout: 5) {
                        usleep(200_000)
                        backBtn.tap()
                        usleep(250_000)
                    }
                }
            }
        }
    }

    /// 3. Bottom tab switching across Clipboard <-> Devices <-> Settings.
    func testTabTransitionsSmoothness() throws {
        let options = XCTMeasureOptions()
        options.iterationCount = iterationCount

        measure(
            metrics: [
                XCTOSSignpostMetric.navigationTransitionMetric,
                XCTClockMetric(),
            ],
            options: options
        ) {
            for _ in 0..<2 {
                tapFirstMatchingTab(["设备", "Devices", "Устройства", "Dispositivos"])
                usleep(300_000)
                tapFirstMatchingTab(["设置", "Settings", "Настройки", "Configurações"])
                usleep(300_000)
                tapFirstMatchingTab(["剪贴板", "Clipboard", "Буфер обмена", "Área de transferência"])
                usleep(300_000)
            }
        }
    }

    /// 4. Settings root scroll + push/pop navigation across key Settings subpages.
    func testSettingsSubpagesNavigationSmoothness() throws {
        tapFirstMatchingTab(["设置", "Settings", "Настройки", "Configurações"])
        usleep(400_000)

        let subpageIds = ["sync", "history", "clipboard", "storage", "network", "diagnostics", "about"]
        let options = XCTMeasureOptions()
        options.iterationCount = iterationCount

        measure(
            metrics: [
                XCTOSSignpostMetric.navigationTransitionMetric,
                XCTOSSignpostMetric.scrollingAndDecelerationMetric,
                XCTClockMetric(),
            ],
            options: options
        ) {
            for pageId in subpageIds {
                if tapSettingsRow(identifier: pageId) {
                    usleep(250_000)
                    let backBtn = findBackButton()
                    if backBtn.waitForExistence(timeout: 5) {
                        backBtn.tap()
                        usleep(250_000)
                    }
                }
            }
            // Scroll back to top of Settings root so the next iteration starts consistently.
            for _ in 0..<2 {
                if let list = findScrollableContainer() {
                    list.swipeDown(velocity: .fast)
                    usleep(150_000)
                }
            }
        }
    }

    /// 5. Search open, live typing, and dismiss responsiveness.
    func testSearchPageSmoothness() throws {
        let options = XCTMeasureOptions()
        options.iterationCount = iterationCount

        measure(
            metrics: [
                XCTOSSignpostMetric.navigationTransitionMetric,
                XCTClockMetric(),
            ],
            options: options
        ) {
            if tapFirstMatchingTab(["搜索", "Search", "Поиск", "Pesquisar", "Buscar"]) {
                usleep(250_000)
                let input = app.textFields["history-search-input"].exists
                    ? app.textFields["history-search-input"]
                    : app.searchFields.firstMatch
                if input.waitForExistence(timeout: 5) {
                    input.tap()
                    input.typeText("Meeting")
                    usleep(300_000)
                }
                let closeBtn = app.buttons["history-search-close"]
                if closeBtn.exists && closeBtn.isHittable {
                    closeBtn.tap()
                } else {
                    tapFirstMatchingTab(["剪贴板", "Clipboard", "Буфер обмена", "Área de transferência"])
                }
                usleep(250_000)
            }
        }
    }

    // MARK: - Helpers

    @discardableResult
    private func tapFirstMatchingTab(_ labels: [String]) -> Bool {
        let tabBar = app.tabBars.firstMatch
        guard tabBar.waitForExistence(timeout: 3) else { return false }
        for label in labels {
            let btn = tabBar.buttons[label]
            if btn.exists && btn.isHittable {
                btn.tap()
                return true
            }
        }
        return false
    }

    private func findFirstHistoryItem() -> XCUIElement? {
        let rowPredicate = NSPredicate(format: "identifier BEGINSWITH 'history-row-' OR identifier BEGINSWITH 'history-card-'")
        let candidate = app.descendants(matching: .any).matching(rowPredicate).firstMatch
        if candidate.waitForExistence(timeout: 5) && candidate.isHittable {
            return candidate
        }
        return nil
    }

    private func findBackButton() -> XCUIElement {
        let explicitDetail = app.buttons["detail-back"]
        if explicitDetail.exists { return explicitDetail }
        let explicitSettings = app.buttons["settings-back"]
        if explicitSettings.exists { return explicitSettings }
        return app.navigationBars.buttons.element(boundBy: 0)
    }

    private func findScrollableContainer() -> XCUIElement? {
        for candidate in [app.collectionViews.firstMatch, app.tables.firstMatch, app.scrollViews.firstMatch] {
            if candidate.exists {
                return candidate
            }
        }
        return app.scrollViews.firstMatch.waitForExistence(timeout: 3) ? app.scrollViews.firstMatch : nil
    }

    private func tapSettingsRow(identifier: String) -> Bool {
        let target = app.descendants(matching: .any)[identifier].firstMatch

        for _ in 0..<4 {
            if target.exists && target.isHittable {
                target.tap()
                return true
            }
            if let container = findScrollableContainer() {
                container.swipeUp(velocity: .default)
                usleep(150_000)
            }
        }
        if target.exists && target.isHittable {
            target.tap()
            return true
        }
        return false
    }
}
