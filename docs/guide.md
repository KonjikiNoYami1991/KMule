<a id="english"></a>

# Using KMule

**English** · [Italiano](#italiano) · [← KMule](../README.md)

## First start

1. Open `http://<address>:4711`. The interface speaks [ten languages](#languages).
2. Enter the **setup code** printed at the end of the installation (also in
   `journalctl -u kmule`, or in the Docker logs) and choose a password.
3. Forward **TCP 4662** and **UDP 4672** on the router to the machine: the first
   gives a High ID, the second lets Kad work. The status bar at the top shows the
   server, whether the ID is high or low, and whether Kad is open or firewalled.
4. In **Sharing**, add the folders to share. Each folder shows what KMule really
   sees: how many files are shared, or why none are (missing folder, no read
   permission, files that cannot be read).
5. In **Transfers**, paste `ed2k://` links, or use **Search**. Each download says
   why it is not moving: no sources, queued (with the best queue position), remote
   queue full, sources with Low ID, unreachable sources.

### Server lists

KMule knows two server lists by name, and both are optional: tick or untick them in
**Settings**, and add any number of lists and servers of your own.

| List | Default | Why |
|---|---|---|
| eMule Security, `https://upd.emule-security.org/server.met` | on | Checked by its maintainers, and the list aMule ships as its default. 20 servers on 2026-12-31. |
| shortypower.org, `https://shortypower.org/server.met` | off | Named as a source by aMule's documentation, but gathered from several sources: on 2026-12-31 it held 16 servers the curated list leaves out. Nothing found says they are fake, and nothing says who checked them. |

Other addresses that guides still quote (gruk.org, peerates.net) no longer serve a
server list. A server sees the searches of its users and the names of the files they
share, so a wider list is your choice, not a default. KMule never adds servers that
other servers or clients suggest, which is how fake servers spread. While no chosen
list can be fetched, KMule uses the servers they held the last time; it does not
come with a list of its own. Sources: [aMule docs, eD2k
servers](https://amule-org.github.io/docs/p2p-networks/ed2k/servers), [aMule wiki,
safe list of servers](https://wiki.amule.org/wiki/Keep_a_safe_list_of_servers).

### Kad nodes, obfuscation, HTTPS

The Kad node list comes from `https://upd.emule-security.org/nodes.dat`; it can be
changed in **Settings**, like the protocol obfuscation (on by default, can be made
mandatory or turned off). The web port answers both `http://` and `https://`, the
latter with a certificate KMule makes for itself (its fingerprint is in the log and
in Settings). Even so, keep the web interface on the local network, and put a
reverse proxy or a VPN in front of it before exposing it.

## The interface

![A download opened to show its sources](img/sources.png)

- **Transfers**: downloads with a bar of the file's parts (complete, being received,
  and how many sources have each missing one), priority, categories, and the reason
  a download is not moving. A download opens to show its sources: client and
  version, address, how it was found, state and queue position, parts it has, speed.
  Three more views list the uploads in progress, the upload queue and all open
  connections.
- **Long lists**: a compact view with one line per download; filters by state
  (receiving, waiting, stalled, paused) with counts, by category and by words in the
  name; active downloads on top; columns you can hide. Rows are selected with the
  mouse (Ctrl, Shift) or the keyboard (arrows, Shift, Space, Ctrl+A), and one action
  (pause, resume, priority, category, copy links, remove after a confirmation)
  applies to all of them, from the bar at the bottom or from the right-click menu.
  Long names are cut in the middle so that their end stays readable. The view is
  remembered by the browser.
- **Search**: several searches side by side in tabs, on the connected server, on all
  servers, on Kad or on everything; filters for type, size, sources and extension;
  files already shared or being downloaded are marked.
- **IP filter**: KMule refuses connections, sources, servers and Kad contacts whose
  address is in a block list. The list (eMule's `ipfilter.dat` or the PeerGuardian
  text format, also zipped) is downloaded from
  `https://upd.emule-security.org/ipfilter.zip` and refreshed every seven days; the
  address, the level and the interval are in Settings.
- **Sharing**: a file added to a shared folder is noticed within a minute or so, and
  **Read again** looks at once. Between one full reading and the next (ten minutes,
  more where the folders are slow) only the folders' times are looked at, so large
  shares do not keep the disks busy.
- **Temporary folder**: KMule deletes the part files of downloads you remove and
  nothing else. A part file whose `.part.json` is lost or damaged is left alone and
  shown on the Overview page: add its link again and the good parts are kept, or
  delete it there. Files of other programs in that folder are not touched.
- Every table sorts by its columns. Long tables draw only the rows on screen, and
  the page receives only the downloads that changed, so thousands of downloads do
  not slow the page down. The engine never waits for the interface: they are
  separate, and a closed browser costs nothing.

## Preview

A download can be looked at while it is still coming in, and a finished file too,
without copying it anywhere: the file stays on the machine KMule runs on and only
the stretch a player asks for travels. In Transfers the row menu has **Preview**,
and so has every file on the Sharing page.

- Video and audio play in the page when the browser knows the format (MP4, WebM,
  MP3, Ogg, FLAC, WAV). AVI and most Matroska files need a player: **Link for an
  external player** gives an address for VLC, mpv and the like. It serves that one
  file, needs no login and stops working after six hours.
- Pictures are shown, text files show their first 64 KB, ZIP archives show the list
  of their files (other archive formats are not read).
- **Fetch the first and the last part first** does what eMule's preview option did:
  most players need both ends of a file to start and to seek.
- Only parts that passed verification are ever sent. Where data is missing the
  answer says so (HTTP 416 and the list of what is there); nothing is filled in.
- When playing reaches a part that has not arrived, the page says so and goes on
  from the same place once the part is there.
- The type is read from the file's first bytes, not from its name. A program called
  `film.avi`, or a name like `film.avi.exe`, is flagged and never shown. HTML, SVG
  and scripts are never opened in the page either.

There is no transcoder: KMule does not convert formats, so what the browser cannot
play goes to an external player. The calls are listed at the top of
[`internal/web/preview.go`](../internal/web/preview.go). Tried with finished files
of each kind in a browser and with ffprobe through the player link, and with
unfinished downloads both between two KMule on one machine and from the real
network. VLC and mpv themselves have not been tried.

## Languages

The interface is available in English, Italian, Spanish, French, German, Portuguese,
Russian, Simplified Chinese, Japanese and Arabic (written right to left), chosen
from the menu at the bottom of the side bar; the first time it follows the browser.
Numbers and dates follow the language.

English and Italian are the two languages the project writes and checks. **The other
eight are machine translations that no native speaker has reviewed yet**: expect
some awkward wording, and corrections are welcome. Each language is one file in
`internal/web/static/lang/`, listed in `index.json`; a text missing from a language
is shown in English, and `go test ./internal/web` checks every file against English
(unknown keys, empty texts, placeholders, plural forms). Counts follow each
language's plural rules, as the browser knows them: a text holds its forms as
`{0|one:file|other:files}`, with the classes the language has (Russian `few`, Arabic
`two`, `few` and `many`). Japanese and Chinese need none; Russian and Arabic have
forms for part of their texts, and the rest keeps a wording that reads the same with
any number.

---

<a id="italiano"></a>

# Usare KMule

[English](#english) · **Italiano** · [← KMule](../README.md#italiano)

## Primo avvio

1. Apri `http://<indirizzo>:4711`. L'interfaccia parla [dieci lingue](#lingue).
2. Inserisci il **codice di configurazione** stampato alla fine dell'installazione
   (anche in `journalctl -u kmule`, o nei log di Docker) e scegli una password.
3. Inoltra la **TCP 4662** e la **UDP 4672** sul router verso la macchina: la prima
   dà l'ID alto, la seconda fa funzionare Kad. La barra di stato in alto mostra il
   server, se l'ID è alto o basso e se Kad è aperto o dietro firewall.
4. In **Condivisione** aggiungi le cartelle da condividere. Ogni cartella mostra
   quello che KMule vede davvero: quanti file sono condivisi, oppure perché non ce
   ne sono (cartella mancante, permesso di lettura assente, file illeggibili).
5. In **Trasferimenti** incolla i link `ed2k://`, oppure usa **Ricerca**. Ogni
   download dice perché non si muove: nessuna fonte, in coda (con la posizione
   migliore), coda remota piena, fonti con ID basso, fonti irraggiungibili.

### Liste di server

KMule conosce per nome due liste di server, entrambe facoltative: le spunti o le
togli in **Impostazioni**, e aggiungi quante liste e quanti server tuoi vuoi.

| Lista | All'inizio | Perché |
|---|---|---|
| eMule Security, `https://upd.emule-security.org/server.met` | attiva | Controllata da chi la mantiene, ed è la lista predefinita di aMule. 20 server al 31/12/2026. |
| shortypower.org, `https://shortypower.org/server.met` | spenta | Indicata come fonte dalla documentazione di aMule, ma raccolta da più fonti: al 31/12/2026 conteneva 16 server che la lista curata non include. Non risulta nulla che li dica falsi, e nulla che dica chi li ha controllati. |

Altri indirizzi che le guide citano ancora (gruk.org, peerates.net) non servono più
una lista di server. Un server vede le ricerche dei suoi utenti e i nomi dei file
che condividono, quindi una lista più ampia è una tua scelta, non un valore
predefinito. KMule non aggiunge mai server suggeriti da altri server o client, che è
il modo in cui i server falsi si diffondono. Finché nessuna lista scelta è
scaricabile, KMule usa i server che contenevano l'ultima volta; non ne porta una con
sé. Fonti: [documentazione aMule, server
eD2k](https://amule-org.github.io/docs/p2p-networks/ed2k/servers), [wiki aMule,
lista sicura di server](https://wiki.amule.org/wiki/Keep_a_safe_list_of_servers).

### Nodi Kad, offuscamento, HTTPS

La lista dei nodi Kad viene da `https://upd.emule-security.org/nodes.dat`; si cambia
in **Impostazioni**, come l'offuscamento del protocollo (attivo di norma, si può
rendere obbligatorio o spegnere). La porta web risponde sia a `http://` sia a
`https://`, quest'ultimo con un certificato che KMule si crea da sé (l'impronta è
nel registro e in Impostazioni). Tieni comunque l'interfaccia sulla rete locale e,
prima di esporla, mettile davanti un reverse proxy o una VPN.

## L'interfaccia

![Un download aperto per mostrare le sue fonti](img/sources-it.png)

- **Trasferimenti**: download con la barra delle parti del file (complete, in
  ricezione, e quante fonti hanno ciascuna parte mancante), priorità, categorie e il
  motivo per cui un download è fermo. Un download si apre per mostrare le sue fonti:
  client e versione, indirizzo, come è stata trovata, stato e posizione in coda,
  parti possedute, velocità. Altre tre viste elencano gli upload in corso, la coda
  di upload e tutte le connessioni aperte.
- **Liste lunghe**: una vista compatta con una riga per download; filtri per stato
  (in ricezione, in attesa, fermi, in pausa) con i conteggi, per categoria e per
  parole nel nome; download attivi in alto; colonne che puoi nascondere. Le righe si
  selezionano con il mouse (Ctrl, Maiusc) o con la tastiera (frecce, Maiusc, Spazio,
  Ctrl+A), e un'azione (pausa, ripresa, priorità, categoria, copia dei link,
  rimozione dopo conferma) vale per tutte, dalla barra in basso o dal menu del tasto
  destro. I nomi lunghi sono tagliati nel mezzo, così la fine resta leggibile. La
  vista viene ricordata dal browser.
- **Ricerca**: più ricerche affiancate in schede, sul server collegato, su tutti i
  server, su Kad o su tutto insieme; filtri per tipo, dimensione, fonti ed
  estensione; i file già condivisi o in download sono segnalati.
- **Filtro IP**: KMule rifiuta connessioni, fonti, server e contatti Kad il cui
  indirizzo è in una lista di blocco. La lista (`ipfilter.dat` di eMule o il formato
  testo PeerGuardian, anche zippata) viene scaricata da
  `https://upd.emule-security.org/ipfilter.zip` e aggiornata ogni sette giorni;
  indirizzo, livello e intervallo sono nelle Impostazioni.
- **Cartella temporanea**: KMule cancella i file parziali dei download che rimuovi e
  nient'altro. Un file parziale che ha perso il suo `.part.json`, o lo ha
  danneggiato, resta dov'è e compare nella Panoramica: aggiungi di nuovo il link e
  le parti buone vengono tenute, oppure eliminalo da lì. I file di altri programmi
  in quella cartella non vengono toccati.
- **Condivisione**: un file aggiunto a una cartella condivisa viene notato entro un
  minuto circa, e **Rileggi** guarda subito. Tra una lettura completa e l'altra
  (dieci minuti, di più dove le cartelle sono lente) si guardano solo gli orari
  delle cartelle, così le condivisioni grandi non tengono occupati i dischi.
- Ogni tabella si ordina per colonna. Le tabelle lunghe disegnano solo le righe a
  schermo e la pagina riceve solo i download cambiati, quindi migliaia di download
  non la rallentano. Il motore non aspetta mai l'interfaccia: sono separati, e un
  browser chiuso non costa nulla.

## Anteprima

Un download si può guardare mentre sta ancora arrivando, e così un file finito,
senza copiarlo da nessuna parte: il file resta sulla macchina dove gira KMule e
viaggia solo il tratto che il player chiede. In Trasferimenti il menu della riga ha
**Anteprima**, e ce l'ha ogni file della pagina Condivisione.

- Video e audio partono nella pagina quando il browser conosce il formato (MP4,
  WebM, MP3, Ogg, FLAC, WAV). AVI e la maggior parte dei Matroska vogliono un
  player: **Link per un player esterno** dà un indirizzo per VLC, mpv e simili.
  Serve solo quel file, non chiede l'accesso e smette di funzionare dopo sei ore.
- Le immagini vengono mostrate, i file di testo mostrano i primi 64 KB, gli archivi
  ZIP l'elenco dei loro file (gli altri formati di archivio non vengono letti).
- **Prendi per prime la prima e l'ultima parte** fa quello che faceva l'opzione di
  anteprima di eMule: quasi tutti i player hanno bisogno dei due estremi del file
  per partire e per spostarsi.
- Vengono inviate solo parti che hanno superato la verifica. Dove i dati mancano la
  risposta lo dice (HTTP 416 e l'elenco di ciò che c'è); nulla viene riempito.
- Quando la riproduzione arriva a una parte non ancora arrivata, la pagina lo dice e
  riprende dallo stesso punto appena la parte c'è.
- Il tipo è letto dai primi byte del file, non dal nome. Un programma chiamato
  `film.avi`, o un nome come `film.avi.exe`, viene segnalato e mai mostrato. Nemmeno
  HTML, SVG e script vengono mai aperti nella pagina.

Non c'è un transcoder: KMule non converte i formati, quindi quello che il browser
non riproduce va a un player esterno. Le chiamate sono elencate in cima a
[`internal/web/preview.go`](../internal/web/preview.go). Provata nel browser con
file finiti di ogni tipo e con ffprobe tramite il link per il player, e con download
non finiti sia tra due KMule sulla stessa macchina sia dalla rete vera. VLC e mpv
non sono stati provati.

## Lingue

L'interfaccia è disponibile in inglese, italiano, spagnolo, francese, tedesco,
portoghese, russo, cinese semplificato, giapponese e arabo (scritto da destra a
sinistra), a scelta dal menu in fondo alla barra laterale; la prima volta segue il
browser. Numeri e date seguono la lingua.

Inglese e italiano sono le due lingue che il progetto scrive e controlla. **Le altre
otto sono traduzioni automatiche che nessun madrelingua ha ancora rivisto**:
aspettati qualche frase goffa, e le correzioni sono benvenute. Ogni lingua è un file
in `internal/web/static/lang/`, elencato in `index.json`; un testo che manca in una
lingua viene mostrato in inglese, e `go test ./internal/web` controlla ogni file
rispetto all'inglese (chiavi sconosciute, testi vuoti, segnaposto, forme plurali). I
conteggi seguono le regole del plurale di ogni lingua, così come le conosce il
browser: un testo tiene le sue forme come `{0|one:file|other:files}`, con le classi
che la lingua ha (il russo `few`, l'arabo `two`, `few` e `many`). Giapponese e
cinese non ne hanno bisogno; russo e arabo hanno le forme per una parte dei testi, e
il resto mantiene una formula che si legge allo stesso modo con qualsiasi numero.
