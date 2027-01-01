<a id="english"></a>

# KMule with Sonarr, Radarr, Prowlarr, Lidarr and the like

**English** · [Italiano](#italiano)

The programs of the *arr family only know torrents and Usenet. KMule speaks to
them in the two languages they understand, so that their requests end up on
eD2K and Kad, with no bridge container in between:

| For them KMule is | Address | What it does |
| --- | --- | --- |
| a **Torznab indexer** | `http://KMULE:4711/arr/torznab` | searches the connected server, the other servers and Kad |
| a **qBittorrent download client** | host `KMULE`, port `4711`, URL base `/arr/qbit` | takes the download, reports its state, says where the finished file is |

![The settings panel](img/arr-settings.png)

## Turn it on

1. In KMule: **Settings → Sonarr, Radarr and the like**, tick the box, **Save**.
   The panel now shows the key. It is a key of its own, not KMule's password,
   and the whole thing is off until you tick the box.
2. **The short way:** in the same panel write the programs' instances, one
   per line (address, a space, API key, found in each program under
   *Settings → General*), check the address at which they reach KMule, and
   press **Link**. KMule adds itself to each of them as indexer and as
   download client, or puts its entry right if it is there already, and keeps
   the instances for later. **Test** shows which ones answer and whether
   KMule is set in them. The steps below are the same thing done by hand.
3. In Sonarr, Radarr, Lidarr…: **Settings → Indexers → + → Torznab**. URL
   `http://KMULE:4711/arr/torznab`, API key = the key. Leave the categories as
   proposed.
4. In the same program: **Settings → Download Clients → + → qBittorrent**.
   Host and port of KMule, **URL Base** `/arr/qbit` (shown with "Show
   advanced"), any user name, password = the key. Recent versions also take
   the key in their "API Key" field instead.
5. With Prowlarr: **Indexers → + → Generic Torznab**, same URL and key.
   Prowlarr then hands the indexer to the other programs. The download client
   is still added in each program.

## Paths and hard links

The finished file goes to `<incoming folder>/<category>/`, where the category
is the one the program sets (`tv-sonarr`, `radarr`, `lidarr`…). Another folder
can be chosen in the panel. The program must see that folder:

- **same machine or same LXC**: nothing to do;
- **separate containers**: mount the same host folder in both. If the path
  differs between the two, add a *Remote Path Mapping* in the program;
- **hard links** (no second copy on disk, and the file stays shared on eD2K)
  need the download folder and the library on the **same file system**,
  mounted as one volume. Otherwise the program copies the file.

An archive (zip, rar, 7z, iso) gets a folder of its own, so that what is
unpacked lies beside it. KMule unpacks zip archives itself; for rar and 7z use
a tool such as Unpackerr.

## What the programs are told

- **No fakes on purpose.** Only files of the right kind are offered (no
  programs among films), with at least 2 sources, and videos of at least 20 MB.
  Files found only on Kad need one source, because each Kad node counts only
  the sources it heard of. Entries that only advertise a file of another
  network ("[torrent …]", "[usenet …]", whose hashes begin with `ed2b01`) are
  left out: nothing can be downloaded from them on eD2K.
  Once per server KMule also searches for words no file can have: a server
  that answers is inventing results, and what it adds to the names is used to
  discard its fakes. All three limits are in the panel.
- **Sources, not seeders.** eD2K has no seeders: the number shown is the
  sources the server or Kad counts.
- **Waiting is not failing.** A download waiting in the sources' queues is
  reported as *queued*, not as stalled. Only a download with no source at all
  for 24 hours (configurable) is reported as *stalled*, which the programs
  show as a warning.
- **Finished files stay shared** and are reported as such, so the programs
  copy or hard-link them and leave them alone. Set a number of days in the
  panel to let them move or remove the file after that.
- **The feed is what was searched.** eD2K has no list of new files, so the RSS
  feed holds what the last searches found. Automation therefore rests on the
  programs' own searches (missing episodes, wanted films), not on the feed.
- **Searches take 15 to 25 seconds**, a whole season about twice that: each
  one goes round all the servers, one server at a time, and the answers do
  not say which search they belong to. They are remembered for 15 minutes.
  Asked for many things at once, KMule still answers within 70 seconds
  (those programs give up after 100) with what it has found by then; the
  searches go on, and what they find later is in the answer to the next
  request and in the feed those programs read every few minutes. Several
  episodes of one season asked together share a single search.

## Downloads that never find a source

Through the qBittorrent interface the programs never learn that a download
failed: the most they show is a warning. KMule can tell them itself, through
their own API. This is **off** until you set the hours; the programs told
are the instances listed in the panel.

When a download of theirs has had no source at all for that many hours, KMule
asks the program that has it on its queue to take it off, blocklist it and
search again. The program then removes the download from KMule on its own.

- Sources come and go on eD2K, so only the time KMule was connected counts,
  and the count starts again whenever a source shows up. A paused download
  is left alone. The least you can set is 6 hours; 72 is a sensible start.
- A download that is half done waits three times as long. One that is nine
  tenths done is never given up.
- One download at a time, ten minutes apart, so that neither the programs
  nor the servers get a burst of new searches.
- A file that was given up is not offered again for 30 days, and the
  program blocklists it too: it cannot come back and go round.
- If a listed program does not answer, nothing is given up and KMule tries
  again an hour later. If no program has the download on its queue, it is
  left as it is.
- The keys are stored in KMule's settings file, readable only by its user.
  They are never written to the log and never sent back to the page: a line
  with the address alone keeps the key it has.

Tried with Sonarr 4.0, Radarr 7.1 and Lidarr 3.1: each took the download off,
blocklisted it and grabbed another release by itself. Readarr answers the
test and has the same queue, but was not tried to the end. Whisparr should
work like Sonarr and Radarr, untried. Prowlarr has no queue: it can be
listed and linked, and is simply never asked.

Linking was tried on fresh installs of Sonarr 4.0, Radarr 7.1, Lidarr 3.1,
Prowlarr 3.2 and Readarr 0.4: each accepted KMule as indexer and download
client, and linking again changed the same entries without making a second.

## What was tried

In the lab, against the real programs and a small private eD2K network:

| Program | Tried | Result |
| --- | --- | --- |
| Sonarr 4.0 | indexer, client, search, grab, import | works end to end, hard link kept, file still shared |
| Radarr 7.1 | the same, fully automatic after adding the film | works end to end |
| Prowlarr 3.2 | Generic Torznab, search, download link | works; the link reaches the programs intact |
| Lidarr 3.1 | indexer, client, search, grab, zip unpacked | works up to Lidarr's own matching of the tracks |
| Readarr 0.4 | indexer and client accepted | not tried further: the project is retired and its metadata no longer answers |

Not tried: Whisparr, Mylar3, LazyLibrarian and the Readarr forks. They use the
same Torznab and qBittorrent interfaces, so they should work, but nobody has
seen it yet. Bazarr has nothing to connect: it only fetches subtitles.

On the real network the two interfaces were tried by hand, without the
programs: searches, episode filter, adding, unpacking, removing.

What the real network showed:

- A search for an episode takes about 20 seconds, a season 25 to 40. Several
  episodes of one season asked together were answered in 15 to 32 seconds.
- With many different titles asked together, the last ones are answered at
  70 seconds with little or nothing, often only what Kad knew. The rest is
  found on a repeated search, or comes through the feed.
- The feed holds the last 100 files. With busy titles, some files found late
  are only seen on a repeated search.
- Kad answers vary from one search to the next: the same words gave between
  14 and 56 files.
- The minimum of 2 sources holds for files only the servers know. Rare
  files with a single source there are not offered; lower the minimum to 1
  if you want them, at the price of more dead files.
- With words like "the" in front, the servers returned fewer files: KMule
  leaves them out of what it asks.

---

<a id="italiano"></a>

# KMule con Sonarr, Radarr, Prowlarr, Lidarr e simili

[English](#english) · **Italiano**

I programmi della famiglia *arr conoscono solo torrent e Usenet. KMule parla
con loro nelle due lingue che capiscono, così le loro richieste finiscono su
eD2K e Kad, senza container ponte in mezzo:

| Per loro KMule è | Indirizzo | Che cosa fa |
| --- | --- | --- |
| un **indexer Torznab** | `http://KMULE:4711/arr/torznab` | cerca sul server connesso, sugli altri server e su Kad |
| un **client di download qBittorrent** | host `KMULE`, porta `4711`, URL base `/arr/qbit` | prende il download, ne riferisce lo stato, dice dov'è il file finito |

## Attivarlo

1. In KMule: **Impostazioni → Sonarr, Radarr e simili**, spunta la casella,
   **Salva**. Il riquadro ora mostra la chiave. È una chiave a parte, non la
   password di KMule, e tutto resta spento finché non spunti la casella.
2. **La via breve:** nello stesso riquadro scrivi le istanze dei programmi,
   una per riga (indirizzo, spazio, chiave API, che trovi in ogni programma
   sotto *Settings → General*), controlla l'indirizzo a cui raggiungono
   KMule e premi **Collega**. KMule si aggiunge da solo in ciascuna come
   indexer e come client di download, oppure sistema la sua voce se c'è già,
   e conserva le istanze per dopo. **Prova** mostra quali rispondono e se
   KMule vi è impostato. I passi qui sotto sono la stessa cosa fatta a mano.
3. In Sonarr, Radarr, Lidarr…: **Settings → Indexers → + → Torznab**. URL
   `http://KMULE:4711/arr/torznab`, API key = la chiave. Lascia le categorie
   proposte.
4. Nello stesso programma: **Settings → Download Clients → + → qBittorrent**.
   Host e porta di KMule, **URL Base** `/arr/qbit` (compare con "Show
   advanced"), nome utente qualsiasi, password = la chiave. Le versioni
   recenti accettano la chiave anche nel campo "API Key".
5. Con Prowlarr: **Indexers → + → Generic Torznab**, stesso URL e stessa
   chiave. Prowlarr passa poi l'indexer agli altri programmi. Il client di
   download va comunque aggiunto in ciascun programma.

## Percorsi e hardlink

Il file finito va in `<cartella dei file in arrivo>/<categoria>/`, dove la
categoria è quella impostata dal programma (`tv-sonarr`, `radarr`, `lidarr`…).
Nel riquadro si può scegliere un'altra cartella. Il programma deve vedere
quella cartella:

- **stessa macchina o stesso LXC**: niente da fare;
- **container separati**: monta la stessa cartella dell'host in entrambi. Se
  il percorso è diverso nei due, aggiungi un *Remote Path Mapping* nel
  programma;
- gli **hardlink** (nessuna seconda copia su disco, e il file resta condiviso
  su eD2K) richiedono che cartella dei download e libreria stiano sullo
  **stesso file system**, montato come un unico volume. Altrimenti il
  programma copia il file.

Un archivio (zip, rar, 7z, iso) riceve una cartella tutta sua, così ciò che
viene estratto gli sta accanto. Gli zip li estrae KMule; per rar e 7z serve
uno strumento come Unpackerr.

## Che cosa viene detto ai programmi

- **Niente falsi, per scelta.** Vengono proposti solo file del tipo giusto
  (niente programmi tra i film), con almeno 2 fonti, e video di almeno 20 MB.
  Ai file trovati solo su Kad basta una fonte, perché ogni nodo Kad conta solo
  le fonti di cui ha sentito parlare. Le voci che pubblicizzano soltanto un
  file di un'altra rete ("[torrent …]", "[usenet …]", con hash che iniziano
  per `ed2b01`) vengono escluse: su eD2K non c'è nulla da scaricare.
  Una volta per server KMule cerca anche parole che nessun file può avere: un
  server che risponde sta inventando i risultati, e ciò che aggiunge ai nomi
  serve a scartare i suoi falsi. I tre limiti sono nel riquadro.
- **Fonti, non seeder.** eD2K non ha seeder: il numero mostrato sono le fonti
  contate dal server o da Kad.
- **Aspettare non è fallire.** Un download in attesa nelle code delle fonti
  risulta *in coda*, non in stallo. Solo un download senza alcuna fonte per 24
  ore (regolabile) risulta *in stallo*, che i programmi mostrano come avviso.
- **I file finiti restano condivisi** e vengono dichiarati tali, quindi i
  programmi li copiano o ne fanno un hardlink e li lasciano stare. Imposta un
  numero di giorni nel riquadro per lasciarli spostare o rimuovere dopo.
- **Il feed è ciò che è stato cercato.** eD2K non ha un elenco dei file nuovi,
  quindi il feed RSS contiene ciò che le ultime ricerche hanno trovato.
  L'automazione poggia perciò sulle ricerche dei programmi (episodi mancanti,
  film voluti), non sul feed.
- **Una ricerca dura da 15 a 25 secondi**, una stagione intera circa il
  doppio: ciascuna fa il giro di tutti i server, un server alla volta, e le
  risposte non dicono a quale ricerca appartengono. Vengono ricordate per 15
  minuti. Anche con molte richieste insieme KMule risponde entro 70 secondi
  (quei programmi rinunciano dopo 100) con ciò che ha trovato fin lì; le
  ricerche proseguono, e ciò che trovano dopo è nella risposta alla
  richiesta successiva e nel feed che quei programmi leggono ogni pochi
  minuti. Più episodi della stessa stagione chiesti insieme condividono una
  sola ricerca.

## Download che non trovano mai una fonte

Dall'interfaccia qBittorrent i programmi non vengono mai a sapere che un
download è fallito: al massimo mostrano un avviso. KMule può dirglielo da
sé, attraverso la loro API. La funzione è **spenta** finché non imposti le
ore; i programmi avvisati sono le istanze elencate nel riquadro.

Quando un loro download è rimasto senza alcuna fonte per quelle ore, KMule
chiede al programma che lo ha in coda di toglierlo, metterlo in blocklist e
cercare di nuovo. Il programma poi rimuove da solo il download da KMule.

- Su eD2K le fonti vanno e vengono: conta solo il tempo in cui KMule era
  connesso, e il conto riparte ogni volta che compare una fonte. Un download
  in pausa non viene toccato. Il minimo impostabile è 6 ore; 72 è un buon
  punto di partenza.
- Un download arrivato a metà aspetta il triplo. Uno ai nove decimi non
  viene mai abbandonato.
- Un download alla volta, a dieci minuti l'uno dall'altro, così né i
  programmi né i server ricevono una raffica di nuove ricerche.
- Un file abbandonato non viene riproposto per 30 giorni, e anche il
  programma lo mette in blocklist: non può tornare e girare in tondo.
- Se un programma in elenco non risponde, non si abbandona nulla e KMule
  riprova dopo un'ora. Se nessun programma ha il download in coda, resta
  com'è.
- Le chiavi stanno nel file di impostazioni di KMule, leggibile solo dal suo
  utente. Non finiscono mai nel registro e non tornano mai alla pagina: una
  riga con il solo indirizzo conserva la chiave che ha.

Provato con Sonarr 4.0, Radarr 7.1 e Lidarr 3.1: ognuno ha tolto il download,
lo ha messo in blocklist e ha preso da solo un'altra release. Readarr
risponde alla prova e ha la stessa coda, ma non è stato provato fino in
fondo. Whisparr dovrebbe funzionare come Sonarr e Radarr, non provato.
Prowlarr non ha una coda: si può elencare e collegare, semplicemente non
gli viene mai chiesto nulla.

Il collegamento è stato provato su installazioni nuove di Sonarr 4.0,
Radarr 7.1, Lidarr 3.1, Prowlarr 3.2 e Readarr 0.4: ognuno ha accettato
KMule come indexer e client di download, e collegare di nuovo ha cambiato le
stesse voci senza crearne una seconda.

## Che cosa è stato provato

In laboratorio, con i programmi veri e una piccola rete eD2K privata:

| Programma | Provato | Esito |
| --- | --- | --- |
| Sonarr 4.0 | indexer, client, ricerca, presa, importazione | funziona da capo a fondo, hardlink mantenuto, file ancora condiviso |
| Radarr 7.1 | lo stesso, tutto automatico dopo aver aggiunto il film | funziona da capo a fondo |
| Prowlarr 3.2 | Generic Torznab, ricerca, link di download | funziona; il link arriva intatto ai programmi |
| Lidarr 3.1 | indexer, client, ricerca, presa, zip estratto | funziona fino all'abbinamento delle tracce fatto da Lidarr |
| Readarr 0.4 | indexer e client accettati | non provato oltre: il progetto è ritirato e i suoi metadati non rispondono più |

Non provati: Whisparr, Mylar3, LazyLibrarian e i fork di Readarr. Usano le
stesse interfacce Torznab e qBittorrent, quindi dovrebbero funzionare, ma
nessuno l'ha ancora visto. Bazarr non ha nulla da collegare: scarica solo
sottotitoli.

Sulla rete vera le due interfacce sono state provate a mano, senza i
programmi: ricerche, filtro degli episodi, aggiunta, estrazione, rimozione.

Che cosa ha mostrato la rete vera:

- La ricerca di un episodio dura circa 20 secondi, una stagione da 25 a 40.
  Più episodi della stessa stagione chiesti insieme hanno avuto risposta in
  15-32 secondi.
- Con molti titoli diversi chiesti insieme, gli ultimi ricevono a 70 secondi
  una risposta con poco o nulla, spesso solo ciò che conosceva Kad. Il resto
  si trova ripetendo la ricerca, oppure arriva dal feed.
- Il feed tiene gli ultimi 100 file. Con titoli molto affollati, alcuni file
  trovati tardi si vedono solo ripetendo la ricerca.
- Le risposte di Kad cambiano da una ricerca all'altra: le stesse parole
  hanno dato fra 14 e 56 file.
- Il minimo di 2 fonti vale per i file che conoscono solo i server. I file
  rari che lì hanno una fonte sola non vengono proposti; abbassa il minimo a
  1 se li vuoi, al prezzo di più file morti.
- Con parole come "the" davanti i server hanno restituito meno file: KMule
  le toglie da ciò che chiede.
