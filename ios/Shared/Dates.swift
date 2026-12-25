import Foundation

func isoDay(_ s: String) -> Date? { DateFormatter.day.date(from: String(s.prefix(10))) }
func isoDate(_ d: Date) -> String { DateFormatter.day.string(from: d) }

extension DateFormatter {
    private static func fixed(_ format: String) -> DateFormatter {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.calendar = Calendar(identifier: .gregorian)
        f.dateFormat = format
        return f
    }
    static let day = fixed("yyyy-MM-dd")
    static let monthDay = fixed("MMM d")
    static let weekday = fixed("EEE")
    static let weekdayDate = fixed("EEE, MMM d, yyyy")
    static let monthDayYear = fixed("MMM d, yyyy")
    static let monthYear = fixed("MMMM yyyy")
    static let time = fixed("HH:mm")
}

func isoTime(_ iso: String) -> Date? {
    let f = ISO8601DateFormatter()
    f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    return f.date(from: iso) ?? ISO8601DateFormatter().date(from: iso)
}

func ago(_ iso: String, now: Date = .now) -> String {
    guard let d = isoTime(iso) else { return "" }
    let s = now.timeIntervalSince(d)
    switch s {
    case ..<60: return "just now"
    case ..<3600: return "\(Int(s / 60))m ago"
    case ..<86400: return "\(Int(s / 3600))h ago"
    case ..<604_800: return "\(Int(s / 86400))d ago"
    default: return DateFormatter.monthDayYear.string(from: d)
    }
}
