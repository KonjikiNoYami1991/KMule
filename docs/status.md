<a id="english"></a>

# Status: what works, what was tried, what is missing

**English** · [Italiano](#italiano) · [← KMule](../README.md)

KMule is young. This page says what has been seen working, where, and what nobody
has tried yet, so that you can judge before relying on it.

| Area | Content | State |
|---|---|---|
| Base | Downloads and uploads with other eD2K clients, servers, search, web interface, shared folders with diagnosis | done, seen on the real network |
| Reach | Kad, Low ID through a server and through Kad buddies, direct UDP callback, source exchange, sources and search on all servers | done, with the limits below |
| Protocol | Obfuscation between clients, on Kad and toward the server; UDP re-ask; compressed blocks; AICH repair | done, with the limits below |
| Sharing fairly | Credits with secure identification, slot control, PowerShare, file priorities | done, with the limits below |
| Protection | IP filter, VPN with kill switch, DNS of your choice, refusal of misbehaving clients | done; the rules on behaviour are a first set |

## Seen on the real network

On one Windows machine, over one day: servers, Kad and search; High ID and Low ID;
complete downloads, among them Linux images and a 177 MB installer whose SHA-256
matches the official one; more than 200 downloads at once with the interface still
smooth; the first uploads to strangers, about 285 MB; the searches of the *arr
interface, asked by hand.

## Seen on a real Proxmox host

Creating the container, building KMule in it and starting the service (x86-64,
`local-lvm`, `vmbr0`).

## Tested in the lab

Against aMule 3.2.0 and a test eD2K server on a private network:

- eD2K hashes equal to aMule's; files of one and several parts, and of an exact
  multiple of the part size, downloaded from aMule and checked by SHA-256;
- a 30 MB file in several parts and a small one uploaded to aMule and checked;
- server login with High ID, file offer, source requests and keyword search;
- obfuscated connections in both directions, with aMule set to refuse plain ones;
- Kad with aMule on a private network: the nodes find and verify each other over
  obfuscated UDP, the port check passes, keywords published by KMule are stored by
  aMule and found again through it; sources published and found between KMule nodes;
- Kad sources with aMule in both directions: aMule publishes a file's source to
  KMule nodes, another KMule finds it there and downloads the file from aMule; KMule
  publishes a source, aMule finds it through Kad and downloads the file (both
  checked by SHA-256);
- the interface under load (`cmd/kmule-loadtest`, 5,000 downloads with 60 sources
  each, 300,000 sources): 26 table rows in the page whatever the list length, a full
  redraw in about 12 ms, the list answered by the engine in about 80 ms and only the
  changed rows sent, 60 frames a second while scrolling in headless Chromium;
- Low ID through a server: a KMule whose port is closed gets a Low ID from the test
  server; a KMule with a High ID and aMule each ask the server for a callback, the
  Low ID node connects to them and they download its file (checked by SHA-256);
- source exchange with aMule in both directions: a KMule with no server and no Kad,
  given aMule as its only source, learned a second source from aMule and finished
  the file from both; aMule asked that KMule for sources and got one (file checked
  by SHA-256);
- Low ID on Kad, with buddies: a KMule with a closed port and no server found an
  open KMule as its buddy, kept the link to it and published its file with the
  buddy's address; another KMule and aMule each found that source in Kad, asked the
  buddy, were called back by the firewalled node and downloaded the file (checked by
  SHA-256). The other way round too: aMule behind a closed port took a KMule as its
  buddy, and another KMule downloaded aMule's file through it (checked by SHA-256);
- direct UDP callback on Kad: a KMule with a closed TCP port had its UDP port tested
  (aMule and another KMule answered the test), published itself as a source that
  needs no buddy, and connected back when asked with one UDP packet: another KMule
  and aMule each downloaded its file that way (checked by SHA-256 and `cmp`);
- sources and search on all servers: with two test servers, a KMule logged in to the
  first found by search, and then downloaded, a file that only a client of the
  second server had (checked by SHA-256), with Kad switched off;
- UDP re-ask: a KMule waiting in the queue of another KMule kept its place with one
  obfuscated UDP packet per round instead of a TCP connection, and got its rank
  back;
- compressed blocks: a 25 MB text file went from KMule to KMule and from KMule to
  aMule as 10.9 MB on the wire (both checked by SHA-256);
- obfuscated connection to the server: login, search and sources over the key
  exchange and the encrypted stream, against the test server;
- AICH: the hash tree gives the same root as aMule for files of one block, one part,
  exactly two parts and several parts; with one byte damaged on purpose, a KMule
  node repaired its part with recovery data from aMule, and aMule repaired its part
  with recovery data from KMule, fetching one 180 KB block again instead of the 9.28
  MB part;
- credits and secure identification: KMule checked aMule's signature and aMule
  reported the KMule node as identified;
- the upload queue with five clients (three KMule, aMule, one more KMule) on a
  single slot: the client the uploader had taken 40 MB from went ahead of clients
  that had waited longer, its advantage shrinking as it was served; turns passed
  every 10 MB; the client asking for a PowerShare file went to the top at once and
  was served again after each turn;
- a file of 4.7 GB (64-bit offsets, AICH with 32-bit places): aMule downloaded it
  from KMule and KMule from aMule, byte for byte the same, each time with one byte
  damaged on purpose and one 180 KB block repaired;
- installation, update and removal on the [Linux systems listed in the
  guide](install.md#linux-vm-server-raspberry-pi), and the Docker image, all on
  x86-64;
- the VPN with [two real OpenVPN servers](vpn.md#what-was-tried), and [Sonarr,
  Radarr, Lidarr and Prowlarr](arr.md#what-was-tried).

## Not tried yet

- KMule on Linux on the real network, and runs of several days;
- on a real Proxmox host: mounts, USB drives, fixed addresses, `--network`,
  `--update` and `--uninstall`;
- NAS devices, a Raspberry Pi, commercial VPN providers;
- the macOS client;
- the *arr programs themselves on the real network;
- VLC and mpv with the preview link;
- a callback asked to a Low ID aMule, and aMule or eMule as the buddy of a KMule.

## Known limits

These matter on the real network:

- Obfuscation covers the connections between clients, Kad and the connection to the
  server (when the server has an obfuscation port). The UDP requests to the other
  servers are still plain. The server side was only tried against KMule's own test
  server.
- Credits follow eMule's formula and count only for a client that proved its
  identity (or whose user hash never came with a key). The identity key is the
  protocol's 384-bit RSA, kept in `identity.json` in the data folder: keep that file
  with the rest of the data, or the credits earned with other clients are lost.
- PowerShare is set per shared file on the Sharing page: on, on until the file has
  been uploaded a chosen number of times its size, or on while the file is rare.
  Rare means at most N complete sources, taken as the middle value of what the
  clients asking for the file report in their requests (eMule's extended request);
  until someone reports, the file counts as rare. Clients asking for a PowerShare
  file come before all others in the queue. A file's priority (very low to release)
  multiplies the score with eMule's figures. Both can be set on one file or on all
  the files left by the name filter. The rare mode was seen working between KMule
  nodes; aMule took KMule's extended requests without trouble, but its own reports
  were not observed.
- Upload slots are automatic for new installations: the upload limit divided by the
  speed aimed at per slot (50 KB/s unless changed), from 2 to 100; with no limit, 20
  or more as the upload grows. When all slots are busy and together stay under 85%
  of the limit for ten seconds, with clients waiting, one more slot is opened, up to
  twice the usual number. A turn in a slot ends after 10 MB or one hour when someone
  waits; one address holds two slots at most. An installation made before this
  version keeps its fixed number of slots until it is set to 0 in the settings. The
  opening of extra slots for slow clients is covered by unit tests only: the lab has
  no slow clients.
- Protection refuses upload for two hours to a client that presents KMule's own user
  hash, changes user hash more than three times in an hour at the same address and
  port, asks for the same file sooner than every 590 seconds four times (eMule's
  rule), or sent at least two damaged blocks making up 32% or more of what it sent
  for a repaired part. One address waits in the queue with three clients at most. No
  rule looks at client names or mod strings. The refused clients are listed under
  Transfers, where a ban can be lifted, and the whole thing can be turned off in the
  settings. The rules are covered by unit tests and a normal aMule download passed
  untouched; no rule has met a real misbehaving client yet. Bans are kept across
  restarts.
- AICH repairs a part only when the file's AICH hash is trusted: it came with the
  link (`h=` field), or ten sources at different addresses reported the same one
  (eMule's rule). The hash is not yet taken from search results or from Kad. Files
  shared before this version are hashed once more, in the background, to build their
  tree.
- Kad reaches sources with an open port, firewalled sources that have a buddy and
  firewalled sources that take a direct UDP callback (source type 6). A firewalled
  KMule tests its own UDP port, and with it open it is reached directly and looks
  for no buddy. Not confirmed: KMule downloading from a firewalled aMule that way,
  because aMule runs its UDP test only through nodes it has never talked to, which a
  lab of four nodes does not have; the same holds for KMule's test on the real
  network, where it picks such strangers from a walk through Kad. The test does not
  track a UDP port changed by a router: behind such a router KMule goes through a
  buddy. A buddy serves one client at a time, as in eMule, and with obfuscation set
  to required neither a buddy nor the UDP test is used, because they cannot ask for
  it. What Kad stores for the network is lost on restart.
- The requests to the other servers over UDP (sources and "global" search) were only
  tried against KMule's own test server, written from the formats in aMule's source
  code: real servers may differ in details. Low ID sources that another server
  reports are left out, since only that server can call them.
- Changing the TCP port or the download folders takes effect after a restart.

## Planned next

Installation on real hosts and longer runs on the real network, with the fixes they
will call for. Then the gaps listed under the [known limits](#known-limits).

---

<a id="italiano"></a>

# Stato: che cosa funziona, che cosa è stato provato, che cosa manca

[English](#english) · **Italiano** · [← KMule](../README.md#italiano)

KMule è giovane. Questa pagina dice che cosa è stato visto funzionare, dove, e che
cosa nessuno ha ancora provato, così puoi giudicare prima di farci affidamento.

| Area | Contenuto | Stato |
|---|---|---|
| Base | Download e upload con altri client eD2K, server, ricerca, interfaccia web, cartelle condivise con diagnosi | fatto, visto sulla rete vera |
| Raggiungibilità | Kad, ID basso tramite server e tramite i buddy di Kad, callback diretta via UDP, scambio fonti, fonti e ricerca su tutti i server | fatto, con i limiti qui sotto |
| Protocollo | Offuscamento tra client, su Kad e verso il server; richiesta UDP alle code; blocchi compressi; riparazione AICH | fatto, con i limiti qui sotto |
| Condivisione equa | Crediti con identificazione sicura, controllo degli slot, PowerShare, priorità dei file | fatto, con i limiti qui sotto |
| Protezione | Filtro IP, VPN con kill switch, DNS a scelta, rifiuto dei client scorretti | fatto; le regole sul comportamento sono un primo gruppo |

## Visto sulla rete vera

Su una macchina Windows, nell'arco di un giorno: server, Kad e ricerca; ID alto e ID
basso; download completi, fra cui immagini di Linux e un programma da 177 MB con lo
SHA-256 uguale a quello ufficiale; più di 200 download insieme con l'interfaccia
sempre fluida; i primi upload a sconosciuti, circa 285 MB; le ricerche
dell'interfaccia per gli *arr, chieste a mano.

## Visto su un host Proxmox vero

La creazione del container, la compilazione di KMule al suo interno e l'avvio del
servizio (x86-64, `local-lvm`, `vmbr0`).

## Provato in laboratorio

Contro aMule 3.2.0 e un server eD2K di prova su una rete privata:

- hash eD2K uguali a quelli di aMule; file di una e di più parti, e di dimensione
  multipla esatta della parte, scaricati da aMule e verificati con SHA-256;
- un file da 30 MB in più parti e uno piccolo inviati ad aMule e verificati;
- accesso al server con ID alto, offerta dei file, richiesta di fonti e ricerca per
  parole chiave;
- connessioni offuscate nei due sensi, con aMule impostato per rifiutare quelle in
  chiaro;
- Kad con aMule su una rete privata: i nodi si trovano e si verificano su UDP
  offuscato, il controllo della porta riesce, le parole chiave pubblicate da KMule
  vengono conservate da aMule e ritrovate tramite lui; fonti pubblicate e trovate
  tra nodi KMule;
- fonti Kad con aMule nei due versi: aMule pubblica la fonte di un file sui nodi
  KMule, un altro KMule la trova lì e scarica il file da aMule; KMule pubblica una
  fonte, aMule la trova via Kad e scarica il file (entrambi verificati con SHA-256);
- l'interfaccia sotto carico (`cmd/kmule-loadtest`, 5.000 download con 60 fonti
  ciascuno, 300.000 fonti): 26 righe di tabella nella pagina qualunque sia la
  lunghezza della lista, un ridisegno completo in circa 12 ms, la lista restituita
  dal motore in circa 80 ms e inviate solo le righe cambiate, 60 fotogrammi al
  secondo durante lo scorrimento in Chromium senza schermo;
- ID basso tramite server: un KMule con la porta chiusa riceve un ID basso dal
  server di prova; un KMule con ID alto e aMule chiedono ciascuno al server una
  callback, il nodo con ID basso si collega a loro e scaricano il suo file
  (controllato con SHA-256);
- scambio fonti con aMule nei due sensi: un KMule senza server né Kad, con aMule
  come unica fonte, ha imparato da aMule una seconda fonte e ha finito il file da
  entrambe; aMule ha chiesto fonti a quel KMule e ne ha ricevuta una (file
  controllato con SHA-256);
- ID basso su Kad, con i buddy: un KMule con la porta chiusa e senza server ha
  trovato un KMule aperto come buddy, ha tenuto il collegamento con lui e ha
  pubblicato il suo file con l'indirizzo del buddy; un altro KMule e aMule hanno
  trovato quella fonte in Kad, hanno chiesto al buddy, sono stati richiamati dal
  nodo dietro firewall e hanno scaricato il file (controllato con SHA-256). Anche al
  contrario: aMule con la porta chiusa ha preso un KMule come buddy, e un altro
  KMule ha scaricato il file di aMule passando da lui (controllato con SHA-256);
- callback diretta via UDP su Kad: un KMule con la porta TCP chiusa ha fatto provare
  la sua porta UDP (aMule e un altro KMule hanno risposto alla prova), si è
  pubblicato come fonte che non ha bisogno di buddy e si è collegato a chi glielo
  chiedeva con un solo pacchetto UDP: un altro KMule e aMule hanno scaricato così il
  suo file (controllato con SHA-256 e `cmp`);
- fonti e ricerca su tutti i server: con due server di prova, un KMule collegato al
  primo ha trovato con la ricerca, e poi scaricato, un file che aveva solo un client
  del secondo server (controllato con SHA-256), con Kad spento;
- richiesta UDP alle code: un KMule in attesa nella coda di un altro KMule ha
  mantenuto il posto con un pacchetto UDP offuscato per giro al posto di una
  connessione TCP, e ha ricevuto la sua posizione;
- blocchi compressi: un file di testo da 25 MB è passato da KMule a KMule e da KMule
  ad aMule come 10,9 MB sulla rete (entrambi controllati con SHA-256);
- connessione offuscata al server: accesso, ricerca e fonti attraverso lo scambio di
  chiavi e il flusso cifrato, con il server di prova;
- AICH: l'albero degli hash dà la stessa radice di aMule per file di un blocco, di
  una parte, di due parti esatte e di più parti; con un byte rovinato apposta, un
  nodo KMule ha riparato la sua parte con i dati di recupero di aMule, e aMule ha
  riparato la sua con quelli di KMule, riprendendo un solo blocco da 180 KB invece
  della parte da 9,28 MB;
- crediti e identificazione sicura: KMule ha verificato la firma di aMule e aMule ha
  indicato il nodo KMule come identificato;
- la coda di upload con cinque client (tre KMule, aMule, un altro KMule) su un solo
  slot: il client da cui l'uploader aveva preso 40 MB è passato davanti a chi
  aspettava da più tempo, con un vantaggio che cala man mano che viene servito; i
  turni passano ogni 10 MB; il client che chiede un file in PowerShare è salito
  subito in cima ed è stato servito di nuovo dopo ogni turno;
- un file da 4,7 GB (offset a 64 bit, AICH con posizioni a 32 bit): aMule lo ha
  scaricato da KMule e KMule da aMule, identico byte per byte, ogni volta con un
  byte rovinato apposta e un solo blocco da 180 KB riparato;
- installazione, aggiornamento e rimozione sui [sistemi Linux elencati nella
  guida](install.md#linux-vm-server-raspberry-pi-1), e l'immagine Docker, tutto su
  x86-64;
- la VPN con [due server OpenVPN veri](vpn.md#che-cosa-è-stato-provato), e [Sonarr,
  Radarr, Lidarr e Prowlarr](arr.md#che-cosa-è-stato-provato).

## Non ancora provato

- KMule su Linux sulla rete vera, e sessioni di più giorni;
- su un host Proxmox vero: montaggi, dischi USB, indirizzi fissi, `--network`,
  `--update` e `--uninstall`;
- i NAS, un Raspberry Pi, i provider VPN commerciali;
- il client per macOS;
- i programmi *arr veri e propri sulla rete vera;
- VLC e mpv con il link dell'anteprima;
- una callback chiesta a un aMule con ID basso, e aMule o eMule come buddy di un
  KMule.

## Limiti noti

Sulla rete vera contano:

- L'offuscamento copre le connessioni tra client, Kad e la connessione al server
  (quando il server ha una porta per l'offuscamento). Le richieste UDP agli altri
  server sono ancora in chiaro. Il lato server è stato provato solo con il server di
  prova di KMule.
- I crediti seguono la formula di eMule e contano solo per un client che ha provato
  la propria identità (o il cui hash utente non si è mai presentato con una chiave).
  La chiave d'identità è la RSA a 384 bit del protocollo, tenuta in `identity.json`
  nella cartella dei dati: conserva quel file con il resto dei dati, altrimenti i
  crediti guadagnati presso gli altri client vanno persi.
- PowerShare si imposta per ogni file nella pagina Condivisione: attivo, attivo
  finché il file non è stato inviato un numero scelto di volte la sua dimensione,
  oppure attivo finché il file è raro. Raro vuol dire al massimo N fonti complete,
  prese come valore centrale di ciò che i client che chiedono il file riferiscono
  nelle loro richieste (la richiesta estesa di eMule); finché nessuno riferisce, il
  file conta come raro. I client che chiedono un file in PowerShare passano davanti
  a tutti gli altri nella coda. La priorità di un file (da molto bassa a release)
  moltiplica il punteggio con i valori di eMule. Si impostano su un file o su tutti
  quelli lasciati dal filtro per nome. La modalità per i file rari è stata vista
  funzionare tra nodi KMule; aMule ha accettato senza problemi le richieste estese
  di KMule, ma le sue segnalazioni non sono state osservate.
- Gli slot di upload sono automatici per le nuove installazioni: il limite di upload
  diviso per la velocità cercata per slot (50 KB/s se non la cambi), da 2 a 100;
  senza limite, 20 o più al crescere dell'upload. Quando tutti gli slot sono
  occupati e insieme restano sotto l'85% del limite per dieci secondi, con client in
  attesa, se ne apre uno in più, fino al doppio del numero normale. Un turno in uno
  slot finisce dopo 10 MB o un'ora quando qualcuno aspetta; un indirizzo tiene al
  massimo due slot. Un'installazione fatta prima di questa versione conserva il suo
  numero fisso di slot finché non lo porti a 0 nelle impostazioni. L'apertura di
  slot in più per i client lenti è coperta solo da test unitari: in laboratorio non
  ci sono client lenti.
- La protezione nega l'upload per due ore a un client che presenta l'hash utente di
  KMule stesso, cambia hash utente più di tre volte in un'ora dallo stesso indirizzo
  e porta, chiede lo stesso file prima di 590 secondi per quattro volte (la regola
  di eMule), o ha inviato almeno due blocchi danneggiati pari al 32% o più di quanto
  ha inviato per una parte riparata. Un indirizzo resta in coda con tre client al
  massimo. Nessuna regola guarda i nomi dei client o le stringhe delle mod. I client
  rifiutati sono elencati in Trasferimenti, dove il blocco si può togliere, e tutto
  si può spegnere nelle impostazioni. Le regole sono coperte da test unitari e un
  normale download di aMule è passato indenne; nessuna regola ha ancora incontrato
  un vero client scorretto. I blocchi restano anche dopo un riavvio.
- AICH ripara una parte solo quando l'hash AICH del file è fidato: è arrivato con il
  link (campo `h=`), oppure dieci fonti a indirizzi diversi hanno riferito lo stesso
  (la regola di eMule). L'hash non viene ancora preso dai risultati di ricerca né da
  Kad. I file condivisi prima di questa versione vengono passati un'altra volta, in
  sottofondo, per costruire il loro albero.
- Kad raggiunge le fonti con la porta aperta, quelle dietro firewall che hanno un
  buddy e quelle dietro firewall che accettano la callback diretta via UDP (fonti di
  tipo 6). Un KMule dietro firewall prova la propria porta UDP, e se è aperta viene
  raggiunto direttamente e non cerca un buddy. Non confermato: KMule che scarica
  così da un aMule dietro firewall, perché aMule fa la sua prova UDP solo tramite
  nodi con cui non ha mai parlato, che un laboratorio di quattro nodi non ha; lo
  stesso vale per la prova di KMule sulla rete vera, dove sceglie questi sconosciuti
  da una ricerca dentro Kad. La prova non segue una porta UDP cambiata dal router:
  dietro un router così KMule passa da un buddy. Un buddy serve un client alla
  volta, come in eMule, e con l'offuscamento impostato su obbligatorio non si usano
  né il buddy né la prova UDP, perché non possono chiederlo. Quello che Kad conserva
  per la rete si perde al riavvio.
- Le richieste agli altri server via UDP (fonti e ricerca "globale") sono state
  provate solo con il server di prova di KMule, scritto a partire dai formati del
  sorgente di aMule: i server veri possono differire nei dettagli. Le fonti con ID
  basso segnalate da un altro server vengono scartate, perché solo quel server può
  richiamarle.
- Il cambio della porta TCP o delle cartelle di download vale dopo un riavvio.

## Prossimi passi

L'installazione su host veri e sessioni più lunghe sulla rete vera, con le
correzioni che richiederanno. Poi i buchi elencati nei [limiti noti](#limiti-noti).
