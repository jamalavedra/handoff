import Foundation
import Testing
@testable import Handoff

// The same cases as web/src/quickadd.test.ts, so the grammar stays one grammar. Tuesday 13 Oct 2026.
private let today = isoDay("2026-10-13")!
private let members = [QuickRef(id: "m1", name: "Marta"), QuickRef(id: "a1", name: "Legal bot"), QuickRef(id: "m2", name: "Mar")]
private let projects = [QuickRef(id: "p1", name: "Sales"), QuickRef(id: "p2", name: "Q4 Launch")]
private func parse(_ s: String) -> QuickParsed { parseQuickAdd(s, members: members, projects: projects, now: today) }

struct QuickAddTests {
    @Test func readsTheWorkedExample() {
        let p = parse("Send contract to legal tomorrow @marta #Sales !1")
        #expect(p.title == "Send contract to legal")
        #expect(p.due == "2026-10-14")
        #expect(p.assignee?.id == "m1")
        #expect(p.project?.id == "p1")
        #expect(p.priority == 1)
    }

    @Test(arguments: [("Review NDA @legal-bot", "a1"), ("Review NDA @Legal bot today", "a1"), ("Call @mar", "m2"), ("Call @marta", "m1"), ("Plan @marta-ish party", nil)])
    func matchesTheLongestName(_ text: String, _ id: String?) { #expect(parse(text).assignee?.id == id) }

    @Test(arguments: [("Plan #q4-launch", "p2"), ("Plan #Sales-ops review", nil), ("Plan #Sales, then ship", "p1")])
    func matchesProjects(_ text: String, _ id: String?) { #expect(parse(text).project?.id == id) }

    @Test func leavesUnknownWordsAndEmailsAlone() {
        let p = parse("Email joan@example.com about #hiring and @nobody")
        #expect(p.title == "Email joan@example.com about #hiring and @nobody")
        #expect(p.assignee == nil && p.project == nil)
    }

    @Test(arguments: [
        ("x today", "2026-10-13"), ("x friday", "2026-10-16"), ("x on tuesday", "2026-10-20"), ("x next week", "2026-10-19"),
        ("x in 3 days", "2026-10-16"), ("x by Oct 20", "2026-10-20"), ("x 2 jan", "2027-01-02"), ("x 2026-11-30", "2026-11-30"),
        ("x feb 30", nil), ("x feb 29", "2028-02-29"), ("Book the monday standup room", "2026-10-19"), ("Fix todays bug", nil),
    ])
    func dates(_ text: String, _ due: String?) { #expect(parse(text).due == due) }

    @Test(arguments: [("Ship p0", 0), ("Upgrade p10 cluster", nil), ("Wow!1", nil)])
    func priorityOnlyAsItsOwnWord(_ text: String, _ priority: Int?) { #expect(parse(text).priority == priority) }

    @Test(arguments: [
        ("Water plants every day", "daily", "2026-10-13"), ("Send report every friday", "weekly", "2026-10-16"), ("x every tuesday", "weekly", "2026-10-13"),
        ("1:1 every other week", "biweekly", "2026-10-13"), ("Pay rent monthly", "monthly", "2026-10-13"), ("Renew domain yearly", "yearly", "2026-10-13"),
        ("Invoice monthly from Oct 20", "monthly", "2026-10-20"),
    ])
    func repeats(_ text: String, _ kind: String, _ due: String) {
        #expect(parse(text).repeat == kind)
        #expect(parse(text).due == due)
    }

    @Test func nothingTypedIsNothing() {
        #expect(parse("").title == "")
        #expect(parse("   @marta tomorrow ").title == "")
    }

    @Test(arguments: [
        ("2026-10-13", "Today"), ("2026-10-14", "Tomorrow"), ("2026-10-12", "Yesterday"), ("2026-10-16", "Fri"),
        ("2026-10-01", "Oct 1"), ("2026-11-03", "Nov 3"), ("2027-01-02", "Jan 2, 2027"), ("soon", "soon"),
    ])
    func dueLabels(_ due: String, _ text: String) { #expect(dueText(due, now: today) == text) }

    @Test(arguments: [
        ("weekly", "2026-10-16", "Every Friday"), ("biweekly", "2026-10-13", "Every other Tuesday"), ("daily", "2026-10-16", "Every day"),
        ("weekly", nil, "Every week"), ("monthly", "2026-10-01", "Every month on the 1st"), ("monthly", "2026-10-12", "Every month on the 12th"),
        ("monthly", "2026-10-23", "Every month on the 23rd"), ("yearly", "2026-10-14", "Every year on Oct 14"),
    ])
    func schedules(_ kind: String, _ due: String?, _ text: String) { #expect(scheduleLabel(kind, due: due) == text) }

    @Test func groupsByDueDate() {
        let dues: [(String, String?)] = [("a", "2026-10-20"), ("b", nil), ("c", "2026-10-13"), ("d", "2026-10-01"), ("e", "2026-10-14"), ("f", "2026-10-12"), ("g", nil), ("h", "2026-10-13")]
        let got = groupByDue(dues.map { makeTask($0.0, due: $0.1) }, now: today).map { $0.key + ":" + $0.tasks.map(\.id).joined() }
        #expect(got == ["overdue:df", "today:ch", "upcoming:ea", "none:bg"])
        #expect(groupByDue([], now: today).isEmpty)
    }
}

func makeTask(_ id: String, title: String = "T", status: String = "open", priority: Int = 2, due: String? = nil, assignee: MemberRef? = nil, props: [String: PropValue]? = nil) -> Task {
    Task(id: id, title: title, status: status, priority: priority, project: "Sales", project_id: "p1", assignee: assignee, due: due, ready: true, props: props)
}
