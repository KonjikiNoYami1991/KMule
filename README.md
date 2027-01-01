<a id="kmule"></a>
<p align="center"><img src="docs/img/icon.svg" width="128" alt="KMule logo: an orange mule, its muzzle cut into parts like a download bar"></p>
<h1 align="center">KMule</h1>
<p align="center"><b>An eDonkey (eD2K) and Kad client written from scratch for servers.</b><br>
One binary with its own engine and a web interface that stays fast with thousands of downloads.</p>
<p align="center">Proxmox LXC · Docker · Linux · a desktop client for Windows, macOS and Linux</p>
<p align="center"><a href="https://konjikinoyami1991.github.io/KMule/"><kbd>&nbsp;<br>&nbsp;&nbsp;<b>Build your install command</b>&nbsp;&nbsp;<br>&nbsp;</kbd></a></p>
<p align="center">
<a href="#what-it-does">What it does</a> ·
<a href="#install">Install</a> ·
<a href="#how-it-is-built">How it is built</a> ·
<a href="#status">Status</a> ·
<a href="#documentation">Documentation</a>
</p>
<p align="center"><b>English</b> · <a href="#italiano">Italiano</a></p>

![The Transfers page with 420 downloads: three selected, the right-click menu open, the bar of group actions at the bottom](docs/img/transfers.png)

KMule runs where the disks are, day and night, and you use it from a browser or from
its [desktop client](docs/desktop.md). It is not a layer over aMule: servers, Kad,
queues, credits and part repair are its own code, in Go, with the standard library
only. The reference for features is classic eMule with the MorphXT mod, brought up to
date with what eMule's current releases and mods do.

> [!NOTE]
> **KMule is young: try it before you rely on it.** Most of it was proven in a lab
> against aMule 3.2.0. On the real network it has run on one Windows machine, and it
> has been installed on one real Proxmox host. [Status](#status) says what was tried
> and what was not.

## What it does

- **It says why a download is not moving.** No sources, waiting in a queue and at which
  position, queues full, sources behind a Low ID: the reason is on the row, and the
  row opens to show every source.
- **It says why a folder is not shared.** Each folder shows how many files KMule really
  sees, or what stops it: missing folder, no read permission, unreadable files.
- **It works without an open port.** With a Low ID it is still reached through the
  server, through Kad buddies, or with a direct UDP callback. Only two clients that are
  both closed cannot meet.
- **It changes VPN by itself and comes back with care.** Several `.ovpn` files in order,
  failover, a return only once the preferred tunnel has proved stable, and a kill
  switch.

| Area | What is there |
|---|---|
| **Networks** | eD2K servers and Kad; protocol obfuscation between clients, on Kad and toward the server |
| **Transfers** | Part map of each file, sources with client, state and queue position, priorities, categories, source exchange, AICH repair of damaged parts |
| **Long lists** | One line per download, filters by state, category and name, multiple selection, group actions, right-click menu, keyboard |
| **Search** | The connected server, all servers, Kad or everything; several searches in tabs; filters by type, size, sources and extension |
| **Uploads** | Credits with secure identification, automatic slots, PowerShare, a priority for each file |
| **Protection** | IP filter that updates itself; clients that break the rules are refused, judged by what they do and not by their name |
| **Preview** | Watch, listen or look while the file is still arriving, in the page or in your own player |
| **Sonarr, Radarr and the like** | KMule is their Torznab indexer and their qBittorrent client, with [no bridge in between](docs/arr.md) |
| **DNS** | A resolver of your choice, such as Pi-hole or AdGuard Home, with a test |
| **Interface** | Ten languages, dark and light, HTTP and HTTPS, from the phone too |

| Every source of a download | Search on servers and Kad |
|---|---|
| [![A download opened to show its sources](docs/img/sources.png)](docs/img/sources.png) | [![Results of a search, with files already shared or downloading marked](docs/img/search.png)](docs/img/search.png) |
| **VPN on a backup profile** | **The desktop client on a remote KMule** |
| [![The VPN page while on a backup profile](docs/img/vpn.png)](docs/img/vpn.png) | [![The desktop client connected to a server](docs/img/desktop.png)](docs/img/desktop.png) |

_The screenshots show the real interface filled with made-up data: invented or freely
distributable files, addresses from ranges reserved for tests and examples._

## Install

**The short way is the [command builder](https://konjikinoyami1991.github.io/KMule/).**
Choose where KMule goes, the folders, the drives and the address; copy one command;
paste it. It also writes the commands to update and to remove.

By hand, download the source (there are no releases: KMule is built on the machine it
runs on) and start the line for your system.

```bash
mkdir -p kmule && cd kmule
# where curl is missing, put "wget -qO-" in place of "curl -fsSL"
curl -fsSL https://github.com/KonjikiNoYami1991/KMule/archive/refs/heads/main.tar.gz | tar -xz --strip-components=1
```

```bash
# Proxmox: on the host, as root. Creates a Debian 13 LXC with KMule inside
./proxmox/create-kmule-lxc.sh

# Linux, in a VM, on a server or in an LXC you already have: as root
./install.sh

# Docker: as root. The folders must belong to the user KMule runs as
mkdir -p data/kmule/state data/kmule/downloads data/kmule/shared
chown -R 1000:1000 data/kmule
docker compose -f docker/kmule/compose.yaml up -d --build
docker compose -f docker/kmule/compose.yaml logs kmule
```

Then:

1. open `http://<address>:4711` and enter the **setup code** printed at the end;
2. forward **TCP 4662** and **UDP 4672** on the router, for a High ID and an open Kad;
3. keep port **4711** on the local network.

| Where | Good to know |
|---|---|
| **Proxmox LXC** | Host folders and USB drives mounted where you want them, fixed address or DHCP |
| **Linux** | Debian, Ubuntu, Fedora, the RHEL family, Arch, openSUSE, Alpine; a service with a user of its own |
| **Docker** | Notes for Synology, QNAP and UGREEN; a second compose file adds the VPN |
| **Windows, macOS, Linux desktop** | The [desktop client](docs/desktop.md), built with one command and Go 1.26 |

Options, mounts, updates and removal: [installation guide](docs/install.md).

## How it is built

```mermaid
flowchart LR
  B[Browser] -->|HTTP or HTTPS, 4711| W
  C[Desktop client] -->|HTTPS| W
  R[Sonarr, Radarr...] -->|Torznab, qBittorrent API| W
  subgraph K[kmule: one binary, unprivileged user]
    W[Web interface and API] --> E[Engine]
  end
  E --> N[eD2K servers, Kad, other clients]
  H[kmule -vpn-helper: optional, root] -->|OpenVPN and nftables| T[Tunnel and kill switch]
  H -->|state of the tunnel| E
```

- **The engine never waits for the interface.** They are separate, and a closed browser
  costs nothing. The page receives only the downloads that changed and draws only the
  rows on screen: with 5,000 downloads and 300,000 sources a full redraw took about
  12 ms in the lab.
- **Root stays out of it.** KMule runs as a user with no privileges. Tunnels and
  firewall belong to a small helper that does nothing else, and only if you use the VPN.
- **No dependencies.** Go's standard library and nothing more on the server. The
  desktop client is a module of its own, so its libraries never get there.

## Status

| Where | What was seen |
|---|---|
| **Real network** | One Windows machine, one day: servers, Kad, search, High ID and Low ID, more than 200 downloads at once, complete files, the first uploads to strangers |
| **Real Proxmox host** | The container created, KMule built and started in it |
| **Lab** | Transfers, obfuscation, source exchange, Kad, Low ID, credits and part repair with aMule 3.2.0; VPN failover with two OpenVPN servers; Sonarr, Radarr, Lidarr and Prowlarr |
| **Not tried yet** | Linux on the real network for days; NAS devices and Raspberry Pi; commercial VPN providers; the macOS client; mounts, USB drives, fixed addresses, updates and removal on a real Proxmox host |

Every test, and the known limits: [status in detail](docs/status.md).

## Documentation

| Guide | What is inside |
|---|---|
| [Installation](docs/install.md) | Every system, mounts and USB drives, fixed addresses, updates, removal, folder permissions |
| [Using KMule](docs/guide.md) | First start, server lists, the interface, preview, languages |
| [Desktop client](docs/desktop.md) | KMule on this computer, or the window of the one on your server |
| [VPN](docs/vpn.md) | Profiles, failover, return, kill switch, DNS |
| [Sonarr, Radarr and the like](docs/arr.md) | Linking them, paths and hard links, downloads that never find a source |
| [Status](docs/status.md) | What was tried, what was not, known limits |
| [Security](SECURITY.md) | How to report a problem in private |

## Development

```bash
go test ./...
go build -o kmule ./cmd/kmule && ./kmule -data ./data/dev -listen 127.0.0.1:4711
```

Go 1.24 or later. `cmd/ed2k-testserver` is a minimal eD2K server for the lab,
`cmd/kmule-loadtest` serves the interface over thousands of made-up downloads to measure
it, and `KMULE_DEBUG=1` logs every packet exchanged with other clients. The comparison of
engines that came before KMule is still in [`trial/`](trial/README.md).

Most of KMule's code is written by Claude, Anthropic's AI model, under the direction of
the maintainer. Corrections to the eight machine-made translations are
[very welcome](docs/guide.md#languages).

## What you share

KMule is a file sharing program: while it downloads a file it already offers the parts
it has, and it offers every file in the shared folders. What you download and share, and
whether the law where you live allows it, is your responsibility.

## Licence

GNU General Public License, version 2 or later: see [LICENSE](LICENSE). KMule's code is
written from scratch; eMule and MorphXT, whose behaviour it follows, are under the same
licence. The licences of Go and of the desktop client's libraries are in
[THIRD_PARTY.txt](THIRD_PARTY.txt); the macOS and Linux desktop clients, which contain an
Apache 2.0 library, are distributed under the GPL version 3.

---

<a id="italiano"></a>
<p align="center"><img src="docs/img/icon.svg" width="128" alt="Logo di KMule: un mulo arancione con il muso diviso in parti come la barra di un download"></p>
<h1 align="center">KMule in italiano</h1>
<p align="center"><b>Un client eDonkey (eD2K) e Kad scritto da zero per i server.</b><br>
Un solo eseguibile, con un motore suo e un'interfaccia web che resta veloce con migliaia di download.</p>
<p align="center">Proxmox LXC · Docker · Linux · un client desktop per Windows, macOS e Linux</p>
<p align="center"><a href="https://konjikinoyami1991.github.io/KMule/"><kbd>&nbsp;<br>&nbsp;&nbsp;<b>Componi il tuo comando di installazione</b>&nbsp;&nbsp;<br>&nbsp;</kbd></a></p>
<p align="center">
<a href="#che-cosa-fa">Che cosa fa</a> ·
<a href="#installazione">Installazione</a> ·
<a href="#come-è-fatto">Com'è fatto</a> ·
<a href="#stato">Stato</a> ·
<a href="#documentazione">Documentazione</a>
</p>
<p align="center"><a href="#kmule">English</a> · <b>Italiano</b></p>

![La pagina Trasferimenti con 420 download: tre selezionati, il menu del tasto destro aperto, la barra delle azioni di gruppo in basso](docs/img/transfers-it.png)

KMule gira dove stanno i dischi, giorno e notte, e lo usi dal browser o dal suo
[client desktop](docs/desktop.md#italiano). Non è uno strato sopra aMule: server, Kad,
code, crediti e riparazione delle parti sono codice suo, in Go, con la sola libreria
standard. Il riferimento per le funzioni è eMule classico con la mod MorphXT, aggiornato
a quello che fanno le versioni e le mod di eMule di oggi.

> [!NOTE]
> **KMule è giovane: provalo prima di farci affidamento.** Quasi tutto è stato
> verificato in laboratorio con aMule 3.2.0. Sulla rete vera ha girato su una macchina
> Windows, ed è stato installato su un host Proxmox vero. In [Stato](#stato) trovi che
> cosa è stato provato e che cosa no.

## Che cosa fa

- **Dice perché un download è fermo.** Nessuna fonte, in coda e in quale posizione, code
  piene, fonti con ID basso: il motivo è sulla riga, e la riga si apre per mostrare
  tutte le fonti.
- **Dice perché una cartella non è condivisa.** Ogni cartella mostra quanti file KMule
  vede davvero, o che cosa glielo impedisce: cartella mancante, permesso di lettura
  assente, file illeggibili.
- **Funziona anche senza una porta aperta.** Con un ID basso viene comunque raggiunto
  tramite il server, tramite i buddy di Kad o con una callback diretta via UDP. Solo due
  client entrambi chiusi non possono incontrarsi.
- **Cambia VPN da solo e torna indietro con giudizio.** Più file `.ovpn` in ordine, il
  passaggio alla riserva, il ritorno solo quando il tunnel principale si è dimostrato
  stabile, e un kill switch.

| Ambito | Che cosa c'è |
|---|---|
| **Reti** | Server eD2K e Kad; offuscamento del protocollo tra client, su Kad e verso il server |
| **Trasferimenti** | Mappa delle parti di ogni file, fonti con client, stato e posizione in coda, priorità, categorie, scambio fonti, riparazione AICH delle parti danneggiate |
| **Liste lunghe** | Una riga per download, filtri per stato, categoria e nome, selezione multipla, azioni di gruppo, menu del tasto destro, tastiera |
| **Ricerca** | Il server collegato, tutti i server, Kad o tutto insieme; più ricerche in schede; filtri per tipo, dimensione, fonti ed estensione |
| **Upload** | Crediti con identificazione sicura, slot automatici, PowerShare, una priorità per ogni file |
| **Protezione** | Filtro IP che si aggiorna da solo; i client che violano le regole vengono rifiutati, giudicati da quello che fanno e non dal nome |
| **Anteprima** | Guardi, ascolti o sfogli il file mentre sta ancora arrivando, nella pagina o nel tuo player |
| **Sonarr, Radarr e simili** | KMule è il loro indexer Torznab e il loro client qBittorrent, [senza ponti in mezzo](docs/arr.md#italiano) |
| **DNS** | Un resolver a tua scelta, come Pi-hole o AdGuard Home, con una prova |
| **Interfaccia** | Dieci lingue, scura e chiara, HTTP e HTTPS, anche dal telefono |

| Tutte le fonti di un download | Ricerca su server e Kad |
|---|---|
| [![Un download aperto per mostrare le sue fonti](docs/img/sources-it.png)](docs/img/sources-it.png) | [![I risultati di una ricerca, con segnati i file già condivisi o in download](docs/img/search-it.png)](docs/img/search-it.png) |
| **VPN su un profilo di riserva** | **Il client desktop su un KMule remoto** |
| [![La pagina VPN mentre è in uso un profilo di riserva](docs/img/vpn-it.png)](docs/img/vpn-it.png) | [![Il client desktop collegato a un server](docs/img/desktop.png)](docs/img/desktop.png) |

_Le schermate mostrano l'interfaccia vera riempita con dati inventati: file di fantasia o
liberamente distribuibili, indirizzi di reti riservate a prove ed esempi._

## Installazione

**La via breve è il [costruttore di comandi](https://konjikinoyami1991.github.io/KMule/).**
Scegli dove va KMule, le cartelle, i dischi e l'indirizzo; copi un comando; lo incolli.
Scrive anche i comandi per aggiornare e per rimuovere.

A mano, scarica il sorgente (non ci sono release: KMule si compila sulla macchina su cui
gira) e avvia la riga per il tuo sistema.

```bash
mkdir -p kmule && cd kmule
# dove curl non c'è, metti "wget -qO-" al posto di "curl -fsSL"
curl -fsSL https://github.com/KonjikiNoYami1991/KMule/archive/refs/heads/main.tar.gz | tar -xz --strip-components=1
```

```bash
# Proxmox: sull'host, come root. Crea un LXC Debian 13 con KMule dentro
./proxmox/create-kmule-lxc.sh

# Linux, in una VM, su un server o in un LXC che hai già: come root
./install.sh

# Docker: come root. Le cartelle devono appartenere all'utente con cui gira KMule
mkdir -p data/kmule/state data/kmule/downloads data/kmule/shared
chown -R 1000:1000 data/kmule
docker compose -f docker/kmule/compose.yaml up -d --build
docker compose -f docker/kmule/compose.yaml logs kmule
```

Poi:

1. apri `http://<indirizzo>:4711` e inserisci il **codice di configurazione** stampato
   alla fine;
2. inoltra **TCP 4662** e **UDP 4672** sul router, per avere ID alto e Kad aperto;
3. tieni la porta **4711** sulla rete locale.

| Dove | Buono a sapersi |
|---|---|
| **Proxmox LXC** | Cartelle dell'host e dischi USB montati dove vuoi tu, indirizzo fisso o DHCP |
| **Linux** | Debian, Ubuntu, Fedora, la famiglia RHEL, Arch, openSUSE, Alpine; un servizio con un utente suo |
| **Docker** | Note per Synology, QNAP e UGREEN; un secondo file compose aggiunge la VPN |
| **Windows, macOS, Linux desktop** | Il [client desktop](docs/desktop.md#italiano), che si compila con un comando e Go 1.26 |

Opzioni, montaggi, aggiornamenti e rimozione: [guida all'installazione](docs/install.md#italiano).

## Come è fatto

```mermaid
flowchart LR
  B[Browser] -->|HTTP o HTTPS, 4711| W
  C[Client desktop] -->|HTTPS| W
  R[Sonarr, Radarr...] -->|API Torznab e qBittorrent| W
  subgraph K[kmule: un eseguibile, utente senza privilegi]
    W[Interfaccia web e API] --> E[Motore]
  end
  E --> N[Server eD2K, Kad, altri client]
  H[kmule -vpn-helper: facoltativo, root] -->|OpenVPN e nftables| T[Tunnel e kill switch]
  H -->|stato del tunnel| E
```

- **Il motore non aspetta mai l'interfaccia.** Sono separati, e un browser chiuso non
  costa nulla. La pagina riceve solo i download cambiati e disegna solo le righe a
  schermo: con 5.000 download e 300.000 fonti, in laboratorio un ridisegno completo ha
  richiesto circa 12 ms.
- **Root resta fuori.** KMule gira come utente senza privilegi. Tunnel e firewall
  spettano a un piccolo assistente che non fa altro, e solo se usi la VPN.
- **Nessuna dipendenza.** Sul server c'è la libreria standard di Go e basta. Il client
  desktop è un modulo a parte, quindi le sue librerie non ci arrivano mai.

## Stato

| Dove | Che cosa si è visto |
|---|---|
| **Rete vera** | Una macchina Windows, un giorno: server, Kad, ricerca, ID alto e ID basso, più di 200 download insieme, file completi, i primi upload a sconosciuti |
| **Host Proxmox vero** | Il container creato, KMule compilato e avviato al suo interno |
| **Laboratorio** | Trasferimenti, offuscamento, scambio fonti, Kad, ID basso, crediti e riparazione delle parti con aMule 3.2.0; passaggio di VPN con due server OpenVPN; Sonarr, Radarr, Lidarr e Prowlarr |
| **Non ancora provato** | Linux sulla rete vera per giorni; NAS e Raspberry Pi; provider VPN commerciali; il client per macOS; montaggi, dischi USB, indirizzi fissi, aggiornamento e rimozione su un host Proxmox vero |

Tutte le prove e i limiti noti: [stato nel dettaglio](docs/status.md#italiano).

## Documentazione

| Guida | Che cosa contiene |
|---|---|
| [Installazione](docs/install.md#italiano) | Ogni sistema, montaggi e dischi USB, indirizzi fissi, aggiornamenti, rimozione, permessi delle cartelle |
| [Usare KMule](docs/guide.md#italiano) | Primo avvio, liste di server, interfaccia, anteprima, lingue |
| [Client desktop](docs/desktop.md#italiano) | KMule su questo computer, o la finestra di quello sul tuo server |
| [VPN](docs/vpn.md#italiano) | Profili, passaggio alla riserva, ritorno, kill switch, DNS |
| [Sonarr, Radarr e simili](docs/arr.md#italiano) | Come collegarli, percorsi e hardlink, download che non trovano mai una fonte |
| [Stato](docs/status.md#italiano) | Che cosa è stato provato, che cosa no, limiti noti |
| [Sicurezza](SECURITY.md#sicurezza) | Come segnalare un problema in privato |

## Sviluppo

```bash
go test ./...
go build -o kmule ./cmd/kmule && ./kmule -data ./data/dev -listen 127.0.0.1:4711
```

Serve Go 1.24 o successivo. `cmd/ed2k-testserver` è un server eD2K minimo per il
laboratorio, `cmd/kmule-loadtest` serve l'interfaccia sopra migliaia di download inventati
per misurarla, e con `KMULE_DEBUG=1` viene registrato ogni pacchetto scambiato con gli
altri client. Il confronto tra motori che ha preceduto KMule è ancora in
[`trial/`](trial/README.md#italiano).

La maggior parte del codice di KMule è scritta da Claude, il modello di intelligenza
artificiale di Anthropic, sotto la direzione di chi mantiene il progetto. Le correzioni
alle otto traduzioni automatiche sono [molto gradite](docs/guide.md#lingue).

## Che cosa condividi

KMule è un programma di condivisione: mentre scarica un file offre già le parti che ha, e
offre tutti i file delle cartelle condivise. Ciò che scarichi e condividi, e se la legge
del tuo paese lo consente, è una tua responsabilità.

## Licenza

GNU General Public License, versione 2 o successiva: vedi [LICENSE](LICENSE). Il codice di
KMule è scritto da zero; eMule e MorphXT, di cui segue il comportamento, hanno la stessa
licenza. Le licenze di Go e delle librerie del client desktop sono in
[THIRD_PARTY.txt](THIRD_PARTY.txt); i client desktop per macOS e Linux, che contengono una
libreria Apache 2.0, sono distribuiti con la GPL versione 3.
