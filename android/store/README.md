# Play listing

Text and pictures for the store page, to enter in Play Console by hand. Nothing here is uploaded.

| File | Field | Limit |
|---|---|---|
| `en-US/title.txt` | App name | 30 |
| `en-US/short.txt` | Short description | 80 |
| `en-US/full.txt` | Full description | 4000 |
| `en-US/icon.png` | App icon | 512 × 512 |
| `en-US/feature.png` | Feature graphic | 1024 × 500 |
| `en-US/phone/*.png` | Phone screenshots | 2 to 8 |

The pictures come from the instrumented tests (`../ci/test.sh`), of the demo workspace.

Play Console also asks for things only the owner can answer: a privacy policy's address, a sign-in for
reviewers (a workspace with a pairing code), and the data safety form. For that form, this is what the
app does: it sends what people write, attach and dictate only to the workspace's server they sign in to;
dictation goes through the device's own speech service; push goes through Google's, when the server has
it on; there are no ads, analytics or trackers; traffic is encrypted; signing out removes what the app
kept, except tasks and text that weren't saved to the server yet.
