KMule, desktop client
=====================

KMule in its own window. It can run KMule on this computer, or connect to
a KMule on your server, or both. The first window asks which.

Start
-----
Windows  Unpack the folder and double-click kmule-desktop.exe. It is not
         signed: SmartScreen may say so ("More info", then "Run anyway").
         It needs the WebView2 runtime, which Windows 11 has; on Windows 10
         without it, KMule offers to install it.
macOS    Move KMule.app to Applications. It is not signed by Apple, so a
         downloaded copy has to be let through once, in Terminal:
         xattr -dr com.apple.quarantine /Applications/KMule.app
Linux    Run ./kmule-desktop. It needs GTK 4 and WebKitGTK 6.0
         (Debian/Ubuntu: libgtk-4-1 libwebkitgtk-6.0-4).

Where things are
----------------
Windows  %LOCALAPPDATA%\KMule
macOS    ~/Library/Application Support/KMule
Linux    ~/.local/share/kmule
Finished files go to Downloads/KMule until you choose another folder.
A folder named "data" beside the program is used instead if there is one:
that keeps everything together, and is how to go on with the data of the
console version (stop that one first: the two cannot run on the same data).

Passwords of servers are kept by the system (Credential Manager, keychain,
Secret Service), never in KMule's files.

Close, quit, remove
-------------------
Closing the window leaves KMule running beside the clock: quit from there,
or with "Quit KMule" in the window. The Program page changes this.
Before deleting the program, untick "Open ed2k:// links" and "Start with
the system" on that page.

No VPN and no kill switch on Windows and macOS: there KMule uses whatever
connection the computer has.
