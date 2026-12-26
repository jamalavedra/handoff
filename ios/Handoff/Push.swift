import SwiftUI
import UserNotifications

final class AppDelegate: NSObject, UIApplicationDelegate, UNUserNotificationCenterDelegate, ObservableObject {
    @Published var opened: Route? // what the notification someone tapped is about
    @Published var token: String?
    // The task or note on screen, whose notifications need no banner.
    static var showing: Route?

    func application(_: UIApplication, didFinishLaunchingWithOptions _: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        UNUserNotificationCenter.current().delegate = self
        return true
    }
    func application(_: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken data: Data) {
        token = data.map { String(format: "%02x", $0) }.joined()
    }
    func userNotificationCenter(_: UNUserNotificationCenter, didReceive r: UNNotificationResponse) async {
        let about = pushed(r.notification.request.content.userInfo)
        await MainActor.run { opened = about }
    }
    func userNotificationCenter(_: UNUserNotificationCenter, willPresent n: UNNotification) async -> UNNotificationPresentationOptions {
        let about = pushed(n.request.content.userInfo)
        return await MainActor.run { about != nil && about == Self.showing ? [] : [.banner, .sound, .list] }
    }
}

// A push carries {task, kind}, or {note, kind}, beside what iOS shows.
func pushed(_ info: [AnyHashable: Any]) -> Route? { subject(task: info["task"] as? String, note: info["note"] as? String) }

// Push registers this phone with the workspace, on servers that can send to it.
@MainActor
final class Push: ObservableObject {
    @Published private(set) var canAsk = false
    private(set) var token: String?

    // refresh runs when the app opens: iOS may have changed the token since.
    func refresh(_ session: Session?) async {
        guard let c = session?.client, let out: PushOut = try? await c.get("/api/app/push"), out.apns else { canAsk = false; return }
        switch await UNUserNotificationCenter.current().notificationSettings().authorizationStatus {
        case .notDetermined: canAsk = true
        case .authorized, .provisional, .ephemeral: UIApplication.shared.registerForRemoteNotifications()
        default: canAsk = false
        }
    }

    func ask() async {
        canAsk = false
        if (try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound, .badge])) == true {
            UIApplication.shared.registerForRemoteNotifications()
        }
    }

    // end stops pushes on this phone itself: the server may be out of reach when someone signs out.
    func end() {
        UIApplication.shared.unregisterForRemoteNotifications()
        UNUserNotificationCenter.current().removeAllDeliveredNotifications()
    }

    func received(_ token: String?, _ session: Session) {
        guard let token, session.signedIn, let c = session.client else { return }
        self.token = token
        #if DEBUG
        let environment = "sandbox"
        #else
        let environment = "production"
        #endif
        Job { let _: Ignored? = try? await c.tool("register_device", ["platform": "ios", "token": token, "environment": environment]) }
    }
}
