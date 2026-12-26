import XCTest

@MainActor
final class AppUITests: XCTestCase {
    private var server: StubServer!
    private var app: XCUIApplication!

    override func setUp() async throws {
        continueAfterFailure = false
        server = try StubServer()
        app = XCUIApplication()
        app.launchArguments = ["-reset", "-workspaceHost", "localhost:\(server.port)", "-taskScope", "today"]
        XCUIDevice.shared.appearance = .light
    }
    override func tearDown() async throws {
        if let run = testRun, run.failureCount > 0 { shot("failed \(name)") }
        app.terminate()
        server.stop()
    }

    // ---- helpers ----

    private func shot(_ name: String) {
        let a = XCTAttachment(screenshot: XCUIScreen.main.screenshot())
        a.name = name
        a.lifetime = .keepAlways
        add(a)
    }
    private func text(_ s: String) -> XCUIElement { app.staticTexts.matching(NSPredicate(format: "label CONTAINS %@", s)).firstMatch }
    private func element(_ s: String) -> XCUIElement { app.descendants(matching: .any).matching(NSPredicate(format: "label CONTAINS %@", s)).firstMatch }
    private func button(_ s: String) -> XCUIElement { app.buttons.matching(NSPredicate(format: "label CONTAINS %@", s)).firstMatch }
    private func see(_ e: XCUIElement, _ line: UInt = #line) { XCTAssertTrue(e.waitForExistence(timeout: 15), "missing: \(e)", line: line) }
    private func tap(_ e: XCUIElement, _ line: UInt = #line) { see(e, line); e.tap() }
    private func eventually(_ what: String, _ line: UInt = #line, _ ok: () -> Bool) {
        for _ in 0..<60 { if ok() { return }; RunLoop.current.run(until: .now + 0.25) }
        XCTFail("never: \(what)", line: line)
    }

    private func signIn(landsOn e: XCUIElement? = nil) {
        app.launch()
        tap(app.buttons["Continue"])
        tap(app.buttons["Have a code?"])
        tap(app.textFields["XXXX-XXXX"])
        app.typeText("GOOD-CODE")
        tap(app.buttons["Redeem"])
        see(e ?? button("Pick a venue"))
    }
    private func openTask() { tap(app.buttons.matching(NSPredicate(format: "label BEGINSWITH 'Pick a venue'")).firstMatch); see(app.buttons["open-chat"]) }

    // ---- tests ----

    func testSigningInAndOut() {
        app.launch()
        tap(app.buttons["Continue"])
        tap(app.buttons["Have a code?"])
        tap(app.textFields["XXXX-XXXX"])
        app.typeText("BAD-CODE")
        tap(app.buttons["Redeem"])
        see(text("invalid, expired"))
        app.textFields["BAD-CODE"].tap()
        app.typeText(String(repeating: XCUIKeyboardKey.delete.rawValue, count: 8) + "GOOD-CODE")
        tap(app.buttons["Redeem"])
        see(button("Pick a venue"))
        // It's still signed in the next time it opens.
        app.terminate()
        app.launchArguments.removeAll { $0 == "-reset" }
        app.launch()
        see(button("Pick a venue"))
        tap(app.buttons["More"])
        app.swipeUp()
        tap(app.buttons["Sign out"].firstMatch)
        see(text("Sign out of Handoff?"))
        eventually("the question's own button") { app.buttons.matching(identifier: "Sign out").allElementsBoundByIndex.contains(where: \.isHittable) }
        app.buttons.matching(identifier: "Sign out").allElementsBoundByIndex.last(where: \.isHittable)?.tap()
        see(app.buttons["Continue"])
    }

    func testEditingATask() {
        signIn()
        openTask()
        let title = app.descendants(matching: .any)["task-title"].firstMatch
        tap(title)
        app.typeText(" downtown\n")
        eventually("the title is saved") { (server.task("acme-1")["title"] as? String)?.contains("downtown") == true }
        tap(app.buttons["Undo"])
        eventually("undo puts it back") { server.task("acme-1")["title"] as? String == "Pick a venue for the spring launch" }

        tap(button("Status: In progress"))
        tap(app.buttons["Open"].firstMatch)
        eventually("the status is saved") { server.task("acme-1")["status"] as? String == "open" }
        tap(button("Due: Today"))
        tap(app.buttons["Tomorrow"])
        eventually("the due date is saved") { server.task("acme-1")["due"] as? String == StubServer.day(1) }
        tap(button("Stage: Shortlist"))
        tap(app.buttons["Booked"])
        eventually("the property is saved") { (server.task("acme-1")["props"] as? [String: Any])?["Stage"] as? String == "Booked" }

        tap(app.buttons["Mark Book: by Friday done"])
        eventually("the todo is ticked") { (server.task("acme-1")["todo_progress"] as? [String: Int])?["done"] == 3 }
        app.swipeUp()
        tap(app.textFields["add-todo"])
        app.typeText("Pay the deposit\n")
        eventually("the todo is added") { (server.task("acme-1")["todos"] as? [[String: Any]])?.last?["text"] as? String == "Pay the deposit" }
        shot("task edited")
    }

    func testChat() {
        signIn()
        openTask()
        server.progress("acme-1", "parking nearby")
        see(element("parking nearby"))
        tap(app.buttons["open-chat"])
        see(button("Dockside Hall"))
        shot("chat live steps")
        // The agent's question is answered with a tap.
        tap(app.buttons["Dockside Hall"])
        eventually("the answer is sent") { server.called("comment").last?["body"] as? String == "Dockside Hall" }
        eventually("the answers go away") { !app.buttons["Keep looking"].exists }

        let composer = app.descendants(matching: .any)["composer"].firstMatch
        tap(composer)
        app.typeText("Thanks @leo")
        tap(app.buttons["Mention Leo Park"])
        app.typeText("see you there")
        tap(app.buttons["Send"])
        eventually("the mention is sent") { server.called("comment").last?["body"] as? String == "Thanks @Leo Park see you there" }

        tap(app.buttons["Reply"].firstMatch)
        app.typeText("Yes")
        tap(app.buttons["Send"])
        eventually("the reply is sent") { server.called("comment").last?["reply_to"] as? String == "c1" }
        shot("chat after replies")
    }

    func testChangesElsewhereShowUp() {
        signIn()
        server.change("acme-2", ["title": "Send the invitations by post"])
        see(button("Send the invitations by post"))
    }

    func testWorkingOffline() {
        signIn()
        server.setDown(true)
        see(text("You're offline"))
        tap(app.buttons["New task"])
        app.typeText("Call the caterer today #launch !1")
        tap(app.buttons["Create"])
        see(text("Waiting to be sent"))
        shot("offline")
        // What was there still shows after a restart without a connection.
        app.terminate()
        app.launchArguments.removeAll { $0 == "-reset" }
        app.launch()
        see(button("Pick a venue"))
        see(text("Waiting to be sent"))
        server.setDown(false)
        eventually("the task is sent") { server.called("create_tasks").count == 1 }
        eventually("nothing is waiting") { !text("Waiting to be sent").exists }
        let sent = (server.called("create_tasks")[0]["tasks"] as? [[String: Any]])?.first
        XCTAssertEqual(sent?["title"] as? String, "Call the caterer")
        XCTAssertEqual(sent?["project"] as? String, "p1")
        XCTAssertEqual(sent?["due"] as? String, StubServer.day(0))
        XCTAssertTrue((sent?["external_id"] as? String)?.hasPrefix("ios-") == true)
    }

    func testCompletingAndUndoing() {
        signIn()
        tap(app.buttons["Complete Send the invitations"])
        eventually("it's done") { server.task("acme-2")["status"] as? String == "done" }
        tap(app.buttons["Undo"])
        eventually("it's open again") { server.task("acme-2")["status"] as? String == "open" }
    }

    func testAGuestSeesOnlySharedTasks() {
        server.become("guest")
        signIn(landsOn: text("Shared with you"))
        XCTAssertFalse(app.buttons["Projects"].exists)
        XCTAssertFalse(app.buttons["New task"].exists)
        shot("guest")
        tap(button("Pick a venue"))
        tap(app.buttons["open-chat"])
        tap(app.descendants(matching: .any)["composer"].firstMatch)
        app.typeText("Hello from outside")
        XCTAssertFalse(app.buttons["Attach files"].exists)
        tap(app.buttons["Send"])
        eventually("the message is sent") { server.called("comment").count == 1 }
        for name in ["list_members", "list_projects", "inbox", "list_attachments", "list_approvals", "search_tasks"] { XCTAssertTrue(server.called(name).isEmpty, "a guest's app asked for \(name)") }
    }

    func testLinksOpenTheirTask() {
        signIn()
        app.launchArguments.removeAll { $0 == "-reset" } // opening a link may start the app again
        app.open(URL(string: "handoff://tasks/acme-1")!)
        see(app.buttons["open-chat"])
    }

    func testEveryScreenInLight() { everyScreen("light") }
    func testEveryScreenInDark() { everyScreen("dark") }

    private func everyScreen(_ look: String) {
        XCUIDevice.shared.appearance = look == "dark" ? .dark : .light
        signIn()
        shot("\(look) 1 today")
        openTask()
        see(text("Floor plan.pdf"))
        shot("\(look) 2 task")
        tap(app.buttons["open-chat"])
        see(button("Dockside Hall"))
        shot("\(look) 3 chat")
        tap(app.buttons["Done"])
        app.navigationBars.buttons.element(boundBy: 0).tap()

        tap(app.buttons["Projects"])
        see(text("Pinned"))
        shot("\(look) 5 projects")
        tap(button("Launch, "))
        see(button("Pick a venue"))
        shot("\(look) project list")
        tap(app.buttons["Pipeline"])
        see(text("Working"))
        shot("\(look) 4 board")
        tap(app.buttons["Notes"])
        tap(button("Launch brief"))
        see(text("80 customers"))
        shot("\(look) note")
        tap(app.buttons["Edit"])
        see(app.textViews.firstMatch)
        app.typeText("New. ")
        tap(app.buttons["Save"])
        eventually("the note is saved") { (server.called("update_note").last?["body"] as? String)?.contains("New. ") == true }
        app.navigationBars.buttons.element(boundBy: 0).tap()

        tap(app.buttons["Search"])
        tap(app.searchFields.firstMatch)
        app.typeText("invit")
        see(text("People and agents"))
        shot("\(look) search")
        app.navigationBars.buttons.element(boundBy: 0).tap()

        tap(button("Inbox"))
        see(button("Leo Park mentioned you"))
        shot("\(look) inbox")

        tap(app.buttons["More"])
        see(text("Ana Ruiz"))
        shot("\(look) more")
        tap(app.buttons["Automations"])
        tap(button("Runs: Write the weekly summary"))
        see(text("Finished"))
        shot("\(look) automations")
        tap(button("Run now: Write the weekly summary"))
        eventually("it runs") { server.called("run_automation").count == 1 }

        tap(app.buttons["Assistant"])
        tap(button("What's overdue?"))
        see(text("One task is overdue"))
        shot("\(look) 6 assistant")
        tap(app.buttons["Done"])

        tap(app.buttons["New task"])
        app.typeText("Send contract tomorrow @leo #Launch !1")
        see(text("Tomorrow"))
        shot("\(look) quick add")
    }
}
