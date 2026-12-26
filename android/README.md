# Handoff for Android

A native app (Kotlin, Jetpack Compose) for the same workspace as the web app, with the same look at
phone width in light and dark. It signs in as a person and uses the web app's own HTTP API.

## What it does

- **Tasks**: My tasks, Today and the lists you saved as pages; projects with their saved views, as a
  list or a board, grouped, sorted and filtered like on the web. A task's page edits everything the
  web's does, its project's own properties included, with Undo where the web has it.
- **Chat** on every task: @mentions, replies, reactions, edit and delete, photos and files, an agent's
  answers to tap, and its steps, live while it works.
- **Notes** (read formatted, edited as markdown), **search**, **automations** with their runs, the
  private **assistant**, and dictation in both chats.
- **Offline**: every list, task and note you have opened still shows. Tasks added offline are kept and
  sent later, once, even if the app stays closed. Other changes need a connection.
- **Quick capture**: share text, links or files to Handoff from any app, a Today widget for the home
  screen, a quick settings tile, and shortcuts on the app's icon.
- **Push**, when the workspace's server has it set up. The server says how to reach Google's push
  service (`GET /api/app/push`), so one build works with every server.
- **Guests** get the tasks shared with them and those chats, and nothing else.

Members, agents and workspace settings are on the web; More links there.

## Sign in

Enter the workspace's address (`acme.example.com`), then ask for a sign-in link and paste it, use a code
from the web app (Settings → Pair a device), or sign in on the workspace's own page inside the app.

## Build

Needs JDK 17 or newer and the Android SDK (platform 37.2). From this directory:

```sh
./gradlew assembleDebug                  # app/build/outputs/apk/debug/app-debug.apk
./gradlew lintDebug testDebugUnitTest    # every warning is an error
```

Debug builds may talk plain http to this machine (`10.0.2.2`, `localhost`); release builds only https.

## Try it, and test it on an emulator

`ci/demo.py` runs a server with a filled workspace and a stand-in for the agent's model. It needs a built
server (`make web && go build -o handoff ./cmd/handoff` in the repository's root), an empty Postgres
database and Python 3. With an emulator running:

```sh
ci/test.sh ../handoff 'postgres://postgres:pg@localhost:55432/demo?sslmode=disable'
```

runs the instrumented tests against it. They do things in the app and ask the server what came of it, and
leave a picture of every screen, light and dark, under
`app/build/outputs/connected_android_test_additional_output`. `.github/workflows/android.yml` does the
same for pull requests, on the oldest Android the app supports and a current one, and keeps the pictures.

## Release

A tag like `android-v1.2.0` runs `.github/workflows/android-release.yml`: it builds that version, signs
it, keeps the signed bundle and APK as artifacts, and sends the bundle to Play's **internal testing**
track. Nothing goes further by itself. Without all five secrets it stops before building:

| Secret | |
|---|---|
| `ANDROID_KEYSTORE_BASE64` | The upload key's keystore: `base64 < upload.jks` |
| `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD` | How to open it |
| `PLAY_SERVICE_ACCOUNT_JSON` | A Google Cloud service account's key, invited in Play Console with permission to release to testing |

Make the key once with `keytool -genkeypair -v -keystore upload.jks -alias upload -keyalg RSA -keysize 4096 -validity 10000`,
and keep a copy somewhere safe. Play only takes uploads by itself after the first one: create the app
there as `app.handoff` and upload the first bundle by hand. `store/` has the listing's text and pictures.

## Where things are

| | |
|---|---|
| `Api.kt`, `Models.kt` | The server's API and its shapes |
| `Store.kt`, `Outbox.kt`, `Live.kt` | Who is signed in, cached queries, changes and Undo; tasks waiting to be sent; live updates |
| `TaskList.kt`, `Events.kt`, `Message.kt`, `QuickAdd.kt` | Logic ported from `web/src`, with its tests; keep them in step |
| `MainActivity.kt`, `Nav.kt` | The shell, what opens it, and moving between screens |
| `Tasks.kt`, `TaskDetail.kt`, `Chat.kt`, `Projects.kt`, `More.kt`, `Assistant.kt` | The screens |
| `Capture.kt`, `Push.kt` | What works outside the app: widget, tile, sending later, notifications |
