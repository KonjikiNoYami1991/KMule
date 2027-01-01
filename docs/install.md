<a id="english"></a>

# Installing KMule

**English** · [Italiano](#italiano) · [← KMule](../README.md)

The **[command builder](https://konjikinoyami1991.github.io/KMule/)** is a page that
writes the commands below for you: where KMule goes (Proxmox LXC, Docker with notes
for Synology, QNAP and UGREEN, a Linux VM, server or Raspberry Pi, the desktop
client), installation, update or removal, the options, and the folders and drives to
use. Its commands download the repository by themselves (the [one-command
form](#one-command) below); a tick switches to a clone that is on the machine
already. The page sends your choices to nobody, and it also works offline: open
[`docs/index.html`](index.html) from your disk.

## One command

For a machine with no clone of the repository. The command downloads the repository
into `/root/kmule` and starts the installer; nothing has to be copied to the machine
first. Add after the script the same arguments as below (`--mount ...`, or
`--update <CTID>` to update):

```bash
bash -c 'set -o pipefail; mkdir -p "$0" && { U="https://github.com/$1/archive/refs/heads/main.tar.gz"; if command -v curl >/dev/null; then curl -fsSL "$U"; else wget -qO- "$U"; fi; } | tar -xz --strip-components=1 -C "$0" && cd "$0" && shift && exec "$@"' /root/kmule KonjikiNoYami1991/KMule \
  ./proxmox/create-kmule-lxc.sh
```

## Proxmox LXC

On the Proxmox host, as root, from the repository's folder:

```bash
./proxmox/create-kmule-lxc.sh
# a host folder for the downloads, a USB drive shared read-only:
./proxmox/create-kmule-lxc.sh \
  --mount /tank/downloads:/srv/kmule:downloads \
  --mount UUID=1234-ABCD:/mnt/films:ro:share
# add storage to a container that exists already:
./proxmox/create-kmule-lxc.sh --add-mounts <CTID> --mount /tank/media:/mnt/media:ro
# update an existing container after `git pull` (or after the download above):
./proxmox/create-kmule-lxc.sh --update <CTID>
# remove KMule from a container; the container, its settings and downloads stay
# (--purge removes the settings too):
./proxmox/create-kmule-lxc.sh --uninstall <CTID>
# a new container with a fixed address instead of DHCP:
IP=192.168.1.50/24 GATEWAY=192.168.1.1 ./proxmox/create-kmule-lxc.sh
# give a fixed address to a container that exists (IP=dhcp goes back):
IP=192.168.1.50/24 GATEWAY=192.168.1.1 ./proxmox/create-kmule-lxc.sh --network <CTID>
```

The script creates an unprivileged Debian 13 container, builds KMule inside it and
starts the `kmule` service. Other settings (`CTID`, `STORAGE`, `BRIDGE`, `DISK`,
`MEMORY`, `CORES`) are listed at the top of the script.

### Address

The container takes its address from DHCP unless you give one: `IP` is the address
with its prefix, `GATEWAY` the router, and `DNS` (one or more servers, separated by
a space) and `VLAN` (a tag from 1 to 4094) are there for the networks that use them.
The values are checked before anything is created (the gateway must be in the
network of the address, and the script warns and waits ten seconds if something
already answers at it), and the last lines show the address to forward the two ports
to. `--network` changes only the address, the gateway and, if you name one, the VLAN
tag (`VLAN=0` takes it away) of the first network card: its MAC address and
everything else stay, and the container is restarted. Only IPv4 is set this way.

### Folders and drives

A mount is `SOURCE:DESTINATION[:ro][:downloads|:share]`: the source is a folder of
the host or a physical drive, the destination is where it appears inside the
container, and you choose both. `downloads` makes it KMule's downloads folder,
`share` a shared folder. A drive is named by the UUID or the label of its file
system, which do not change between boots as `/dev/sdb1` does;
`./proxmox/create-kmule-lxc.sh --list-disks` shows them. For a drive the script
calls [`scripts/mount-disk.sh`](../scripts/mount-disk.sh), which:

- never formats and never repairs: a partition without a file system it can mount is
  refused;
- adds a line with `nofail` to `/etc/fstab`, so the host boots normally without the
  drive (a copy of the file from before is kept);
- makes the empty folder the drive is mounted on unwritable, so that with the drive
  missing nothing fills the system disk by mistake: KMule reports that the folder
  cannot be written;
- mounts NTFS, exFAT and FAT drives for the container's user, since they have no
  Unix permissions. On other file systems only `temp` and `incoming` of the
  downloads mount change owner; for any other folder KMule must write to, the script
  prints the exact `chown`.

A drive plugged in after the boot is mounted with `mount /mnt/kmule/<name>`, then
`pct reboot <CTID>`. `DRY_RUN=1` in front of the command prints the steps and
changes nothing.

### What was tried

Creating the container and installing KMule in it has been done on a real Proxmox
host (x86-64, `local-lvm`, `vmbr0`). Mounts, USB drives, fixed addresses,
`--network`, `--update` and `--uninstall` have not: the drive script was run on test
images (ext4), those container steps against a stand-in for `pct`.

## Linux: VM, server, Raspberry Pi

Also inside an existing LXC. As root, from the repository's folder:

```bash
./install.sh
# optional, on the first install (several shared folders are separated by ":"):
KMULE_DOWNLOADS=/path/to/downloads KMULE_SHARE=/path/to/share:/another ./install.sh
# a physical drive, mounted now and at every boot, as the downloads folder:
./install.sh --mount UUID=1234-ABCD:/mnt/usb:downloads
# remove the program and its services; settings and downloads stay:
./install.sh --uninstall
# the settings too (downloads and shared folders are never deleted):
./install.sh --uninstall --purge
```

Running it again is the update: it rebuilds and restarts KMule and keeps settings
and data. The same script serves these systems:

| System | Service | Tried |
|---|---|---|
| Debian 12 and 13, Ubuntu 24.04 | systemd | yes, x86-64 |
| Fedora, Rocky Linux 9 (the RHEL family) | systemd | yes, x86-64 |
| Arch | systemd | yes, x86-64 |
| openSUSE Leap 15.6 and Tumbleweed | systemd | yes, x86-64 |
| Alpine 3.20 and 3.22 | OpenRC | yes, x86-64 (`apk add bash` first) |
| Raspberry Pi OS, arm64, 32-bit ARM | systemd | the program starts under emulation (arm64, ARMv6); the installer was not run there |

"Tried" means install, update, removal and a second install in a container with the
system's own service manager running, not on real hardware. The script needs Go 1.24
or newer to build: it takes the system's package when that is new enough, otherwise
the current Go from go.dev, checked against its SHA-256. Where `firewalld` or `ufw`
is in force it opens the web port and the two eD2K ports, and closes them again on
removal (`KMULE_FIREWALL=0` leaves the firewall alone; this part has not been run
against a real firewall). On the RHEL family OpenVPN, needed only for the VPN
support, comes from EPEL. Other systems (the BSDs, a Linux without one of those
package managers) are not supported by the script; `go build ./cmd/kmule` still
gives the program.

## Docker and NAS

Any machine with Docker and Compose, from the root of the repository:

```bash
mkdir -p data/kmule/state data/kmule/downloads data/kmule/shared
docker compose -f docker/kmule/compose.yaml up -d --build
docker compose -f docker/kmule/compose.yaml logs kmule   # shows the setup code
# update: fetch the new source, then
docker compose -f docker/kmule/compose.yaml up -d --build
# remove the container and its image; the data folders stay:
docker compose -f docker/kmule/compose.yaml down --rmi local
```

The container runs as user `1000:1000` unless `KMULE_UID` and `KMULE_GID` say
otherwise; the three folders must belong to that user. The folder to share is the
volume mounted on `/shared` in `docker/kmule/compose.yaml`. For other folders, each
with the place you choose inside the container, the builder writes a `mounts.yaml`
that is given to `docker compose` with a second `-f`; a physical drive is first
mounted on the Docker host with `scripts/mount-disk.sh`.

### On a NAS

The image is built on the machine itself, for its own processor (the first time
Docker downloads the Go image, about 300 MB). On a NAS the commands go in over SSH;
the builder has the steps for each. Synology offers Container Manager for DSM 7.2 on
the models it lists, and not on others such as the DS218. On QNAP models with a
32-bit ARM processor some containers do not run, and QNAP names the 32K memory pages
of several models as the cause. UGREEN NAS with UGOS Pro have a Docker app. None of
the three has been tried on a real device: the Docker path was run on an x86-64
Linux machine only.

## Windows and macOS

There is no installer and no ready-made download: the [desktop client](desktop.md)
is built from the source with `./scripts/build-desktop.sh`, and the builder writes
that command too.

**KMule as a console program, Windows only (trial build).**
`./scripts/build-windows.sh` builds `dist/kmule-windows-amd64.zip` on any machine
with Go: one `kmule.exe` with the web interface inside, which keeps everything in a
`data` folder beside it and opens the interface at `http://127.0.0.1:4711`. There is
no VPN and no kill switch on Windows, and the VPN page says so; no service either.
The notes in the package ([`windows/README.txt`](../windows/README.txt)) have the
rest.

## Folder permissions

KMule runs as the `kmule` user. In an unprivileged LXC, a host folder mounted into
the container must be readable (and, for the downloads, writable) by that user as
the host sees it: the container's uid plus 100000 with the default mapping. The
installer prints the uid at the end. For example, for uid 999:

```bash
chown -R 100999:100999 /mnt/data/kmule      # on the Proxmox host
```

A share that KMule cannot read is reported in the **Sharing** page instead of being
silently empty.

Next: [first start](guide.md#first-start).

---

<a id="italiano"></a>

# Installare KMule

[English](#english) · **Italiano** · [← KMule](../README.md#italiano)

Il **[costruttore di comandi](https://konjikinoyami1991.github.io/KMule/)** è una
pagina che scrive per te i comandi qui sotto: dove va KMule (Proxmox LXC, Docker con
le note per Synology, QNAP e UGREEN, una VM, un server o un Raspberry Pi con Linux,
il client desktop), installazione, aggiornamento o rimozione, le opzioni, le
cartelle e i dischi da usare. I suoi comandi scaricano il repository da soli (la
forma a [un solo comando](#un-solo-comando) qui sotto); una spunta passa a un clone
già presente sulla macchina. La pagina non manda le tue scelte a nessuno e funziona
anche senza rete: apri [`docs/index.html`](index.html) dal tuo disco.

## Un solo comando

Per una macchina senza un clone del repository. Il comando scarica il repository in
`/root/kmule` e avvia l'installazione; non devi copiare nulla sulla macchina prima.
Aggiungi dopo lo script gli stessi argomenti di sotto (`--mount ...`, oppure
`--update <CTID>` per aggiornare):

```bash
bash -c 'set -o pipefail; mkdir -p "$0" && { U="https://github.com/$1/archive/refs/heads/main.tar.gz"; if command -v curl >/dev/null; then curl -fsSL "$U"; else wget -qO- "$U"; fi; } | tar -xz --strip-components=1 -C "$0" && cd "$0" && shift && exec "$@"' /root/kmule KonjikiNoYami1991/KMule \
  ./proxmox/create-kmule-lxc.sh
```

## Proxmox LXC

Sull'host Proxmox, come root, dalla cartella del repository:

```bash
./proxmox/create-kmule-lxc.sh
# una cartella dell'host per i download, un disco USB condiviso in sola lettura:
./proxmox/create-kmule-lxc.sh \
  --mount /tank/downloads:/srv/kmule:downloads \
  --mount UUID=1234-ABCD:/mnt/films:ro:share
# aggiungere spazio a un container che esiste già:
./proxmox/create-kmule-lxc.sh --add-mounts <CTID> --mount /tank/media:/mnt/media:ro
# aggiornare un container esistente dopo `git pull` (o dopo lo scaricamento qui sopra):
./proxmox/create-kmule-lxc.sh --update <CTID>
# togliere KMule da un container; il container, le impostazioni e i download
# restano (--purge toglie anche le impostazioni):
./proxmox/create-kmule-lxc.sh --uninstall <CTID>
# un container nuovo con un indirizzo fisso al posto del DHCP:
IP=192.168.1.50/24 GATEWAY=192.168.1.1 ./proxmox/create-kmule-lxc.sh
# dare un indirizzo fisso a un container che esiste (IP=dhcp torna indietro):
IP=192.168.1.50/24 GATEWAY=192.168.1.1 ./proxmox/create-kmule-lxc.sh --network <CTID>
```

Lo script crea un container Debian 13 non privilegiato, ci compila KMule dentro e
avvia il servizio `kmule`. Le altre impostazioni (`CTID`, `STORAGE`, `BRIDGE`,
`DISK`, `MEMORY`, `CORES`) sono elencate in testa allo script.

### Indirizzo

Il container prende l'indirizzo dal DHCP, se non gliene dai uno: `IP` è l'indirizzo
con il prefisso, `GATEWAY` il router, e `DNS` (uno o più server, separati da uno
spazio) e `VLAN` (un tag da 1 a 4094) servono alle reti che li usano. I valori
vengono controllati prima di creare qualcosa (il gateway deve stare nella rete
dell'indirizzo, e lo script avvisa e aspetta dieci secondi se a quell'indirizzo
risponde già qualcuno), e le ultime righe mostrano l'indirizzo verso cui inoltrare
le due porte. `--network` cambia solo l'indirizzo, il gateway e, se ne indichi uno,
il tag VLAN (`VLAN=0` lo toglie) della prima scheda di rete: il suo indirizzo MAC e
tutto il resto restano, e il container viene riavviato. In questo modo si imposta
solo IPv4.

### Cartelle e dischi

Un montaggio è `SORGENTE:DESTINAZIONE[:ro][:downloads|:share]`: la sorgente è una
cartella dell'host o un disco fisico, la destinazione è dove compare dentro il
container, e le scegli entrambe. `downloads` ne fa la cartella dei download di
KMule, `share` una cartella condivisa. Un disco si indica con l'UUID o l'etichetta
del suo file system, che non cambiano da un avvio all'altro come fa `/dev/sdb1`;
`./proxmox/create-kmule-lxc.sh --list-disks` li mostra. Per un disco lo script
chiama [`scripts/mount-disk.sh`](../scripts/mount-disk.sh), che:

- non formatta e non ripara mai: una partizione senza un file system che sa montare
  viene rifiutata;
- aggiunge a `/etc/fstab` una riga con `nofail`, così l'host si avvia normalmente
  anche senza il disco (viene tenuta una copia del file di prima);
- rende non scrivibile la cartella vuota su cui il disco viene montato, così quando
  il disco manca nulla riempie per sbaglio il disco di sistema: KMule segnala che la
  cartella non è scrivibile;
- monta i dischi NTFS, exFAT e FAT per l'utente del container, dato che non hanno
  permessi Unix. Sugli altri file system cambiano proprietario solo `temp` e
  `incoming` del montaggio dei download; per ogni altra cartella in cui KMule deve
  scrivere, lo script stampa il `chown` esatto.

Un disco collegato dopo l'avvio si monta con `mount /mnt/kmule/<nome>`, poi
`pct reboot <CTID>`. `DRY_RUN=1` davanti al comando stampa i passi e non cambia
nulla.

### Che cosa è stato provato

La creazione del container e l'installazione di KMule al suo interno sono state
fatte su un vero host Proxmox (x86-64, `local-lvm`, `vmbr0`). Montaggi, dischi USB,
indirizzi fissi, `--network`, `--update` e `--uninstall` no: lo script dei dischi è
stato eseguito su immagini di prova (ext4), quei passi del container contro un
sostituto di `pct`.

## Linux: VM, server, Raspberry Pi

Anche dentro un LXC esistente. Come root, dalla cartella del repository:

```bash
./install.sh
# facoltativo, alla prima installazione (più cartelle condivise si separano con ":"):
KMULE_DOWNLOADS=/percorso/download KMULE_SHARE=/percorso/condivisa:/un/altro ./install.sh
# un disco fisico, montato ora e a ogni avvio, come cartella dei download:
./install.sh --mount UUID=1234-ABCD:/mnt/usb:downloads
# togliere il programma e i suoi servizi; impostazioni e download restano:
./install.sh --uninstall
# anche le impostazioni (download e cartelle condivise non vengono mai cancellati):
./install.sh --uninstall --purge
```

Rilanciarlo è l'aggiornamento: ricompila e riavvia KMule, e conserva impostazioni e
dati. Lo stesso script serve questi sistemi:

| Sistema | Servizio | Provato |
|---|---|---|
| Debian 12 e 13, Ubuntu 24.04 | systemd | sì, x86-64 |
| Fedora, Rocky Linux 9 (la famiglia RHEL) | systemd | sì, x86-64 |
| Arch | systemd | sì, x86-64 |
| openSUSE Leap 15.6 e Tumbleweed | systemd | sì, x86-64 |
| Alpine 3.20 e 3.22 | OpenRC | sì, x86-64 (prima `apk add bash`) |
| Raspberry Pi OS, arm64, ARM a 32 bit | systemd | il programma parte in emulazione (arm64, ARMv6); lo script di installazione lì non è stato eseguito |

"Provato" vuol dire installazione, aggiornamento, rimozione e una seconda
installazione in un container con il gestore dei servizi del sistema in funzione,
non su hardware vero. Per compilare serve Go 1.24 o successivo: lo script usa il
pacchetto del sistema quando è abbastanza recente, altrimenti il Go attuale da
go.dev, controllato con il suo SHA-256. Dove è attivo `firewalld` o `ufw` apre la
porta web e le due porte eD2K, e le richiude alla rimozione (`KMULE_FIREWALL=0`
lascia stare il firewall; questa parte non è stata eseguita contro un firewall
vero). Sulla famiglia RHEL OpenVPN, che serve solo per il supporto VPN, arriva da
EPEL. Altri sistemi (i BSD, un Linux senza uno di quei gestori di pacchetti) non
sono supportati dallo script; `go build ./cmd/kmule` dà comunque il programma.

## Docker e NAS

Qualsiasi macchina con Docker e Compose, dalla radice del repository:

```bash
mkdir -p data/kmule/state data/kmule/downloads data/kmule/shared
docker compose -f docker/kmule/compose.yaml up -d --build
docker compose -f docker/kmule/compose.yaml logs kmule   # mostra il codice di configurazione
# aggiornare: scarica il nuovo sorgente, poi
docker compose -f docker/kmule/compose.yaml up -d --build
# togliere il container e la sua immagine; le cartelle dei dati restano:
docker compose -f docker/kmule/compose.yaml down --rmi local
```

Il container gira come utente `1000:1000`, salvo indicazione diversa in `KMULE_UID`
e `KMULE_GID`; le tre cartelle devono appartenere a quell'utente. La cartella da
condividere è il volume montato su `/shared` in `docker/kmule/compose.yaml`. Per
altre cartelle, ognuna nel punto del container che scegli tu, il costruttore scrive
un `mounts.yaml` da passare a `docker compose` con un secondo `-f`; un disco fisico
viene prima montato sull'host Docker con `scripts/mount-disk.sh`.

### Su un NAS

L'immagine viene costruita sulla macchina stessa, per il suo processore (la prima
volta Docker scarica l'immagine di Go, circa 300 MB). Su un NAS i comandi si danno
via SSH; il costruttore ha i passi per ognuno. Synology offre Container Manager per
DSM 7.2 sui modelli che elenca, e non su altri come il DS218. Sui modelli QNAP con
processore ARM a 32 bit alcuni container non partono, e QNAP indica come causa le
pagine di memoria da 32K di diversi modelli. I NAS UGREEN con UGOS Pro hanno un'app
Docker. Nessuno dei tre è stato provato su un dispositivo vero: il percorso Docker è
stato eseguito solo su una macchina Linux x86-64.

## Windows e macOS

Non c'è un installatore né un download pronto: il [client
desktop](desktop.md#italiano) si costruisce dal sorgente con
`./scripts/build-desktop.sh`, e il costruttore scrive anche quel comando.

**KMule come programma da console, solo per Windows (versione di prova).**
`./scripts/build-windows.sh` costruisce `dist/kmule-windows-amd64.zip` su qualsiasi
macchina con Go: un solo `kmule.exe` con l'interfaccia web dentro, che tiene tutto
in una cartella `data` accanto a sé e apre l'interfaccia su `http://127.0.0.1:4711`.
Su Windows non ci sono VPN né kill switch, e la pagina VPN lo dice; nemmeno il
servizio. Il resto è nelle note del pacchetto
([`windows/LEGGIMI.txt`](../windows/LEGGIMI.txt)).

## Permessi delle cartelle

KMule gira come utente `kmule`. In un LXC non privilegiato, una cartella dell'host
montata nel container deve essere leggibile (e, per i download, scrivibile) da
quell'utente così come lo vede l'host: l'uid del container più 100000 con la
mappatura predefinita. L'installer stampa l'uid alla fine. Per esempio, con uid 999:

```bash
chown -R 100999:100999 /mnt/data/kmule      # sull'host Proxmox
```

Una condivisione che KMule non riesce a leggere viene segnalata nella pagina
**Condivisione**, invece di restare vuota in silenzio.

Poi: [primo avvio](guide.md#primo-avvio).
