import SwiftUI
import UserNotifications

final class AppDelegate: NSObject, UIApplicationDelegate, UNUserNotificationCenterDelegate, ObservableObject {
    @Published var opened: String? // the task of a notification someone tapped
    @Published var token: String?
    // The task on screen, whose notifications need no banner.
    static var showing: String?

    func application(_: UIApplication, didFinishLaunchingWithOptions _: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        UNUserNotificationCenter.current().delegate = self
        return true
    }
    func application(_: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken data: Data) {
        token = data.map { String(format: "%02x", $0) }.joined()
    }
    func userNotificationCenter(_: UNUserNotificationCenter, didReceive r: UNNotificationResponse) async {
        let task = pushedTask(r.notification.request.content.userInfo)
        await MainActor.run { opened = task }
    }
    func userNotificationCenter(_: UNUserNotificationCenter, willPresent n: UNNotification) async -> UNNotificationPresentationOptions {
        let task = pushedTask(n.request.content.userInfo)
        return await MainActor.run { task != nil && task == Self.showing ? [] : [.banner, .sound, .list] }
    }
}

// A push carries {task, kind} beside what iOS shows.
func pushedTask(_ info: [AnyHashable: Any]) -> String? { (info["task"] as? String).flatMap { $0.isEmpty ? nil : $0 } }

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
