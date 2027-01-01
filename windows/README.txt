KMule for Windows - trial build
================================

This is a first build for trying KMule on Windows. It was compiled on Linux
and has run for a day on one Windows machine, on the real network.

Start
-----
1. Unpack the folder where you like, for example C:\KMule.
2. Double-click kmule.exe. A console window opens with KMule's log, and the
   web interface opens in your browser at http://127.0.0.1:4711
3. At the first start the console shows a setup code: the page asks for it
   and lets you choose the password.
4. Windows asks whether kmule.exe may accept connections: allow it, or other
   clients cannot reach you and you get a Low ID.

The program is not signed, so SmartScreen may warn you the first time:
"More info", then "Run anyway".

To stop KMule, press Ctrl+C in the console window or close it.

Where things are
----------------
Everything is in the folder "data" beside kmule.exe: settings, the files
being downloaded (data\temp) and the finished ones (data\incoming). You can
choose other folders in Settings. To remove KMule, delete the folder.

Ports: TCP 4662 and UDP 4672. Forward them on your router for a High ID.

Options: kmule.exe -data D:\kmule-data -listen :4711
(-listen :4711 lets other computers on your network open the interface.)
Set KMULE_NO_BROWSER=1 to keep the browser from opening.

What is different from Linux
----------------------------
- No VPN and NO KILL SWITCH. KMule starts tunnels and blocks traffic only on
  Linux. Here its traffic uses whatever connection the computer has. If you
  want a VPN, use the VPN's own program and its kill switch.
- It does not install itself as a service and does not start with Windows.
- The install scripts and the command builder are for Linux servers.
- The files in "data" are protected only by your Windows account.
