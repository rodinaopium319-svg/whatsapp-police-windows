# WhatsApp Police (Windows)

A minimal WhatsApp client for Windows with the same dark glass look as Telegram Police.

- Links to your WhatsApp account with a **pairing code** (no QR scan): type your phone number in the box, press Enter, get an 8-character code, then on your phone go to WhatsApp > Settings > Linked devices > Link a device > Link with phone number instead and enter the code.
- Private chats and groups, text messages in and out. In groups every message shows the sender's name, or the phone number when no name is known.
- Reply and pin reply: right-click a message for Reply / Pin reply. A pinned reply stays attached until you unpin it, so several messages can answer the same one.
- Dark translucent glass over a background picture you pick (Background button).
- Log out from the top bar to unlink the device.

Unofficial client, built on [whatsmeow](https://github.com/tulir/whatsmeow). Using it can get the linked number banned by WhatsApp - test with a number you do not care about.

## Run

Unzip, then run `WhatsAppPolice.exe`. Windows may warn about an unknown publisher (the exe is not code-signed) - choose More info > Run anyway.

## Build

GitHub Actions (`build-windows` workflow): builds the Go bridge (`bridge/`, whatsmeow + pure-Go SQLite) into `wapolice-bridge.exe`, builds the Qt 6 app with MSVC, packages both with `windeployqt`, and publishes `WhatsAppPolice-win64.zip` to the `latest` release on manual dispatch.

The app talks to the bridge over stdin/stdout, one JSON object per line.
