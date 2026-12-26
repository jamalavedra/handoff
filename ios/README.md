# Handoff iOS

Native SwiftUI app for Handoff on iPhone. iOS 17 or later, no dependencies. It signs in as a person with the `handoff_session` cookie, like the web app, and mirrors the web app at phone width (`web/src`): same tokens, rows and words.

## Build and test

Open `Handoff.xcodeproj` in Xcode 26 and press Run. Or:

```
xcodebuild test -project Handoff.xcodeproj -scheme Handoff -destination 'platform=iOS Simulator,name=iPhone 17'
```

CI (`.github/workflows/ios.yml`) does the same on every push that touches `ios/`, fails on warnings, and keeps screenshots of every screen in light and dark as artifacts. The UI tests run against `HandoffUITests/StubServer.swift`, a small workspace inside the test target. `HandoffTests/Fixtures/server.json` holds answers recorded from a real server, which the models must be able to read.

## Sign in

1. Enter the workspace host, e.g. `acme.example.com`, or `acme.handoff.localhost:8080` for a local dev server (`make dev`). `http` is used for localhost, `https` everywhere else.
2. **Fastest**: on the web, Settings → "Pair a device" gives you a code. Tap "Have a code?", enter it, done.
3. Otherwise the app shows the web sign-in. Magic links open in Safari, so copy the emailed link and paste it into the field at the top. A dev server shows its link in the page.

The session is kept in the Keychain, on this device only. Signing out clears it, the cached lists and the push registration; tasks not sent yet stay until the same person signs in again.

## Where things are

- `Shared/`: what the app, the widget and the share sheet all use. `Client` (API, Keychain, cache), `Outbox` (tasks written offline, sent later with an `external_id`), `QuickAdd` (a port of `web/src/quickadd.ts`), `Models`, `Theme`.
- `Handoff/Session.swift`: who is signed in, `/api/live`, undo, and `Loader`, which shows the last answer first and then the server's.
- `Handoff/Logic/`: pure code with tests: list filters and groups, markdown, mentions, activity, inbox.
- `Handoff/*View.swift`: the screens.
- `Widgets/`: Today, for the Home and Lock Screen. `Share/`: the share sheet. `Handoff/AddTaskIntent.swift`: "Add a task" for Siri, Shortcuts and the Action Button.

Links: `handoff://tasks/<id>`, `handoff://projects/<id>`, `handoff://notes/<id>`, `handoff://today`, `handoff://add`.

## Push

The app offers notifications when `GET /api/app/push` says `"apns": true`. It registers with `register_device {platform: "ios", token, environment}`, where `environment` is `sandbox` for debug builds and `production` for TestFlight and the App Store. A push carries `task` (or `note`) and `kind` at the top level of its payload, beside `aps`; tapping it opens that page.

## Release

`.github/workflows/ios-release.yml` archives, signs and uploads to TestFlight on a tag like `ios-v1.0`, or by hand. It never submits for review, and does nothing until these repository secrets exist:

| Secret | What it is |
| --- | --- |
| `APP_STORE_CONNECT_KEY` | the whole `.p8` file of an App Store Connect API key with the Admin role (Apple's cloud signing needs it) |
| `APP_STORE_CONNECT_KEY_ID` | its key ID |
| `APP_STORE_CONNECT_ISSUER_ID` | the issuer ID on the same page |
| `APPLE_TEAM_ID` | the ten-character team ID |

Before the first run, in the Apple developer account: register the app ID `app.handoff.ios` with Push Notifications and App Groups, `app.handoff.ios.widgets` and `app.handoff.ios.share` with App Groups, and the group `group.app.handoff.ios`; then create the app in App Store Connect. If `app.handoff.ios` is taken, change it in the project, both `.entitlements` files and `appGroup` in `Shared/Client.swift`. The server's push key needs the same bundle ID as its topic. Store text and screenshots are in `store/`.
