<a id="english"></a>

# The desktop client

**English** · [Italiano](#italiano) · [← KMule](../README.md)

![The desktop client connected to a server, with 400 made-up downloads](img/desktop.png)

The same interface, in a window of its own. It works in two ways, also together, and
the top of the side bar always says which KMule you are looking at:

- **This computer**: KMule runs inside the program. Nothing else to install, no
  password, and no port open for the interface.
- **A server**: the window of a KMule that runs elsewhere. Downloads stay there and
  go on with the client closed. Several servers can be saved.

What the browser does not do: `ed2k://` links open in it (if you say so, and it asks
before adding), the icon beside the clock keeps KMule running with the window
closed, a notification for each finished download, system folder dialogs, opening
finished files, [previews](guide.md#preview) in the system's player, start with the
system.

## Connecting to a server

Type its address. The first time, the client shows the fingerprint of the server's
certificate: compare it with the one in the server's log or under Settings. From
then on any other certificate is refused, and it never falls back to plain HTTP by
itself. A KMule older than the HTTPS support is reached over HTTP and marked as not
encrypted: update it. The password is kept by the system (Credential Manager,
keychain, Secret Service); where there is none, it is not saved.

## Building it

On any machine with Go 1.26 or later, no C compiler needed. The packages end up in
`dist/`:

```bash
./scripts/build-desktop.sh windows/amd64 darwin/arm64 linux/amd64
```

| System | It needs | Notes |
|---|---|---|
| Windows 10 and 11 | WebView2, part of Windows 11 | Not signed: SmartScreen may warn |
| macOS | Nothing | Not signed by Apple: a downloaded copy has to be let through once, see the README in the package |
| Linux | GTK 4 and WebKitGTK 6.0 (`libgtk-4-1 libwebkitgtk-6.0-4`) | On GNOME the icon beside the clock needs the AppIndicator extension; without it, closing the window minimises it |

## Limits

VPN and kill switch exist only where KMule runs on Linux with its helper, so not for
a local KMule on Windows or macOS. The client was tried on Windows and Linux; the
macOS package has only been built, never run.

---

<a id="italiano"></a>

# Il client desktop

[English](#english) · **Italiano** · [← KMule](../README.md#italiano)

![Il client desktop collegato a un server, con 400 download inventati](img/desktop.png)

La stessa interfaccia, in una finestra sua. Funziona in due modi, anche insieme, e
in cima alla barra laterale c'è sempre scritto quale KMule stai guardando:

- **Questo computer**: KMule gira dentro il programma. Niente altro da installare,
  nessuna password e nessuna porta aperta per l'interfaccia.
- **Un server**: la finestra di un KMule che gira altrove. I download restano lì e
  vanno avanti anche a client chiuso. Si possono salvare più server.

Quello che il browser non fa: apre i link `ed2k://` (se lo vuoi tu, e chiede prima
di aggiungerli), l'icona vicino all'orologio tiene acceso KMule a finestra chiusa,
una notifica per ogni download finito, le finestre di sistema per scegliere le
cartelle, l'apertura dei file completati, le [anteprime](guide.md#anteprima) nel
lettore di sistema, l'avvio insieme al sistema.

## Collegarsi a un server

Scrivi l'indirizzo. La prima volta il client mostra l'impronta del certificato del
server: confrontala con quella nel registro del server o nelle Impostazioni. Da lì
in poi rifiuta qualunque altro certificato, e non torna mai da solo all'HTTP in
chiaro. Un KMule precedente al supporto HTTPS viene raggiunto in HTTP e segnato come
non cifrato: aggiornalo. La password la conserva il sistema (Gestione credenziali,
portachiavi, Secret Service); dove manca, non viene salvata.

## Compilarlo

Su qualunque macchina con Go 1.26 o più recente, senza compilatore C. I pacchetti
finiscono in `dist/`:

```bash
./scripts/build-desktop.sh windows/amd64 darwin/arm64 linux/amd64
```

| Sistema | Gli serve | Note |
|---|---|---|
| Windows 10 e 11 | WebView2, già in Windows 11 | Non firmato: SmartScreen può avvisare |
| macOS | Niente | Non firmato da Apple: una copia scaricata va sbloccata una volta, vedi il LEGGIMI nel pacchetto |
| Linux | GTK 4 e WebKitGTK 6.0 (`libgtk-4-1 libwebkitgtk-6.0-4`) | Su GNOME l'icona vicino all'orologio richiede l'estensione AppIndicator; senza, chiudere la finestra la riduce a icona |

## Limiti

VPN e kill switch ci sono solo dove KMule gira su Linux con il suo helper, quindi
non per un KMule locale su Windows o macOS. Il client è stato provato su Windows e
Linux; il pacchetto macOS è solo stato compilato, mai avviato.
