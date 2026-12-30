# KMule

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
