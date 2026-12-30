# KMule engine trial (optional)

**English** · [Italiano](#italiano)

> This kit is optional and separate from KMule itself, which now has its own engine
> (see the [main README](../README.md)). It compares two existing engines and is kept
> as a reference and as a source of test peers. Run its commands from the root of the
> repository. It uses the same ports as KMule (4662, 4711), so keep the two in
> separate containers.

An eDonkey/Kad client designed for servers: Proxmox LXC, VMs, Docker. There are no
releases: it is installed with the commands below, straight from this repository.

Status: **phase 1, engine trial**. Before building KMule's own interface and
management layer, this kit installs two existing engines side by side and measures,
on the same files, which one really downloads and shares:

| Engine | Version | Web interface | Ports to forward |
|---|---|---|---|
| aMule (amuled + amuleapi) | 3.2.0 | `:4711` | TCP 4662, UDP 4672, UDP 4665 |
| MyMule | 1.4.1 | `:4721` | TCP 4762, UDP 4772 |

The archives are downloaded from the official releases and checked with SHA-256.
Obfuscation is on but not required, upload is unlimited and UPnP is off on both,
so the comparison is like for like.

## Installation

**Proxmox LXC** (on the Proxmox host, from a clone of this repository):

```bash
./proxmox/create-lxc.sh
# with host folders:
DOWNLOADS=/mnt/data/kmule SHARE=/mnt/data/shared ./proxmox/create-lxc.sh
```

**Debian/Ubuntu VM or server** (also inside an existing LXC), as root:

```bash
./trial/install.sh
# optional: KMULE_DATA=/path/to/downloads KMULE_SHARE=/path/to/shared ./trial/install.sh
```

**Docker** (Synology Container Manager and similar):

```bash
docker compose up -d --build
```

In `docker-compose.yml` the folder to share is the volume mounted on
`/srv/kmule-trial/shared`. The password and key of the web interfaces are printed
at the end of the installation (in Docker: `docker compose logs trial`).

## Usage

```bash
kmule-trial status          # server, High ID, Kad and number of shared files
kmule-trial add links.txt   # the same ed2k links on both engines
kmule-trial report          # comparison, file by file
```

In Docker: `docker compose exec trial kmule-trial status`, and so on.

Measurements are recorded every minute in `/var/lib/kmule-trial/samples.csv`.
A meaningful comparison needs at least 24 hours and files of different kinds: a
very common one, a rare one, a large one.

The shared folder includes all its subfolders. When new subfolders are added,
MyMule sees them after its service restarts (`kmule-mymule`).

## What has been tested

- Tested in Debian 13 containers: installation, start of both engines, API,
  adding links, measurements, report, sharing from a read-only folder with
  subfolders, restart.
- **Not tested yet**: `proxmox/create-lxc.sh` and the systemd services on a real
  machine, and any transfer on the eDonkey network (the development environment
  cannot reach it).

---

<a id="italiano"></a>

# Prova dei motori per KMule (facoltativa)

> Questo kit è facoltativo e separato da KMule, che ora ha un motore proprio (vedi il
> [README principale](../README.md)). Confronta due motori esistenti e resta come
> riferimento e come fonte di client di prova. I comandi vanno lanciati dalla radice
> del repository. Usa le stesse porte di KMule (4662, 4711): tienili in container
> separati.

[English](#kmule-engine-trial-optional) · **Italiano**

Client eDonkey/Kad pensato per i server: Proxmox LXC, VM, Docker. Niente release:
si installa con i comandi qui sotto, direttamente da questo repository.

Stato: **fase 1, prova dei motori**. Prima di costruire l'interfaccia e la gestione
di KMule, questo kit installa due motori esistenti fianco a fianco e misura, sugli
stessi file, quale scarica e condivide davvero:

| Motore | Versione | Interfaccia web | Porte da inoltrare |
|---|---|---|---|
| aMule (amuled + amuleapi) | 3.2.0 | `:4711` | TCP 4662, UDP 4672, UDP 4665 |
| MyMule | 1.4.1 | `:4721` | TCP 4762, UDP 4772 |

Gli archivi vengono scaricati dai rilasci ufficiali e controllati con SHA-256.
Offuscamento attivo ma non obbligatorio, upload senza limite e UPnP spento su
entrambi, così il confronto è alla pari.

## Installazione

**Proxmox LXC** (sull'host Proxmox, da un clone del repository):

```bash
./proxmox/create-lxc.sh
# con cartelle dell'host:
DOWNLOADS=/mnt/dati/kmule SHARE=/mnt/dati/condivisi ./proxmox/create-lxc.sh
```

**VM o server Debian/Ubuntu** (anche dentro un LXC già esistente), come root:

```bash
./trial/install.sh
# opzionale: KMULE_DATA=/percorso/download KMULE_SHARE=/percorso/condivisi ./trial/install.sh
```

**Docker** (Synology Container Manager e simili):

```bash
docker compose up -d --build
```

Nel `docker-compose.yml` la cartella da condividere è il volume montato su
`/srv/kmule-trial/shared`. Password e chiave delle interfacce web sono stampate a
fine installazione (in Docker: `docker compose logs trial`).

## Uso

```bash
kmule-trial status          # server, ID alto, Kad e numero di file condivisi
kmule-trial add links.txt   # gli stessi link ed2k su entrambi i motori
kmule-trial report          # confronto file per file
```

In Docker: `docker compose exec trial kmule-trial status`, e così via.

Le misure vengono registrate ogni minuto in `/var/lib/kmule-trial/samples.csv`.
Per un confronto sensato servono almeno 24 ore e file di tipo diverso: uno molto
diffuso, uno raro, uno grande.

La cartella condivisa vale con tutte le sottocartelle. Aggiungendo nuove
sottocartelle, MyMule le vede al riavvio del servizio (`kmule-mymule`).

## Cosa è stato collaudato

- Collaudato in container Debian 13: installazione, avvio dei due motori, API,
  aggiunta dei link, misure, rapporto, condivisione da una cartella in sola
  lettura con sottocartelle, riavvio.
- **Non ancora collaudato**: `proxmox/create-lxc.sh` e i servizi systemd su una
  macchina vera, e qualunque trasferimento sulla rete eDonkey (l'ambiente di
  sviluppo non può raggiungerla).
