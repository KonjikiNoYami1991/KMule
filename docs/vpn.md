<a id="english"></a>

# KMule behind a VPN

**English** · [Italiano](#italiano) · [← KMule](../README.md)

![The VPN page while on a backup profile](img/vpn.png)

KMule can run behind OpenVPN tunnels made from the `.ovpn` files that a provider
lets you export. There are no provider accounts or tokens in the program: you import
the files, each with its user name and password, on the **VPN** page.

- **Several profiles, in order.** The first enabled one is the preferred tunnel.
  When it stops working, or stays connected but carries no traffic, KMule moves to
  the next one.
- **A controlled return.** While on a backup profile, the preferred one is tested
  every few minutes beside the tunnel in use, without moving any traffic. KMule goes
  back only after it answered every test for the chosen time (30 minutes by default)
  and never before a minimum stay on the backup. A return that does not last doubles
  the time asked, so the tunnels do not bounce. "Return now" does it by hand.
- **Kill switch, your choice.** On by default: a firewall rule lets the traffic of
  KMule's user leave only through the tunnel; the web interface stays reachable.
  KMule also checks for itself: with the VPN on and no tunnel up, it opens and
  accepts no connection. During a change of tunnel nothing leaves on the plain
  network. It can be switched off on the VPN page: KMule then goes on over the plain
  connection, with your real address, whenever no tunnel is up. The switch was
  checked in the helper's logic and in the interface, not against a live tunnel.
- **Imported files are checked.** A file with directives that run programs, load
  plugins or write files is refused; unknown directives are left out and listed.
- **DNS.** In Settings you can give the resolver KMule uses for its own lookups, for
  example a Pi-hole or AdGuard Home, and test what a name resolves to. With the VPN
  on, a resolver on the local network is reached outside the tunnel (only the DNS
  questions go there); with none set, KMule uses the one the VPN gives.

## How it is built

Tunnels and firewall need root, KMule does not. A small helper, the same program
started as `kmule -vpn-helper`, runs as root and does only that; `install.sh`
installs it as the service `kmule-vpn`, with `openvpn` and `nftables`. In a Proxmox
container the script also allows the tunnel device ([OpenVPN in
LXC](https://pve.proxmox.com/wiki/OpenVPN_in_LXC)); a container made before this
needs `--update` and one restart. For Docker use `docker/kmule-vpn/compose.yaml`,
which adds `NET_ADMIN` and `/dev/net/tun`.

## What was tried

Tested with two real OpenVPN 2.6 servers on a private network: import and refusal of
a file with a script, tunnel up, kill switch (KMule's user cannot reach the plain
network, root can), failover when the preferred server stops, return after the
stable time, doubled time after a relapse, all servers down, helper stopped, VPN
switched off. Not tested: a commercial provider, a real Proxmox host, the systemd
unit.

## What to expect

Most providers do not forward ports, so behind them KMule has a Low ID and a
firewalled Kad. On Kad it then tests its UDP port: with it open, other clients reach
it with one UDP packet and the status bar says "reachable over UDP". Otherwise it
looks for a buddy, an open node that passes connection requests on, and the status
bar says so when it has one. Two nodes that are both firewalled still cannot reach
each other. Every change of tunnel changes the public address and interrupts the
transfers, which then resume. The password of a profile is kept in a file readable
only by KMule's user and root, not encrypted.

---

<a id="italiano"></a>

# KMule dietro una VPN

[English](#english) · **Italiano** · [← KMule](../README.md#italiano)

![La pagina VPN mentre è in uso un profilo di riserva](img/vpn-it.png)

KMule può lavorare dietro tunnel OpenVPN creati dai file `.ovpn` che il provider
permette di esportare. Nel programma non ci sono account né token dei provider:
importi i file, ciascuno con nome utente e password, nella pagina **VPN**.

- **Più profili, in ordine.** Il primo attivo è il tunnel principale. Quando smette
  di funzionare, o resta collegato ma non porta traffico, KMule passa al successivo.
- **Ritorno controllato.** Mentre è su un profilo di riserva, il principale viene
  provato ogni pochi minuti accanto al tunnel in uso, senza spostare traffico. KMule
  ci torna solo dopo che ha risposto a ogni prova per il tempo scelto (30 minuti di
  base) e mai prima di una permanenza minima sulla riserva. Un ritorno che non regge
  raddoppia il tempo richiesto, così i tunnel non rimbalzano. "Torna ora" lo fa a
  mano.
- **Kill switch, a tua scelta.** Attivo se non lo cambi: una regola del firewall
  lascia uscire il traffico dell'utente di KMule solo dal tunnel; l'interfaccia web
  resta raggiungibile. KMule controlla anche da sé: con la VPN attiva e nessun
  tunnel su, non apre né accetta connessioni. Durante un cambio di tunnel nulla esce
  in chiaro. Si può spegnere nella pagina VPN: KMule allora continua sulla
  connessione normale, con il tuo indirizzo reale, ogni volta che nessun tunnel è
  su. L'interruttore è stato controllato nella logica dell'helper e
  nell'interfaccia, non contro un tunnel vero.
- **I file importati vengono controllati.** Un file con direttive che eseguono
  programmi, caricano plugin o scrivono file viene rifiutato; le direttive
  sconosciute vengono tolte ed elencate.
- **DNS.** Nelle Impostazioni puoi indicare il resolver che KMule usa per le sue
  ricerche, per esempio un Pi-hole o un AdGuard Home, e provare come viene risolto
  un nome. Con la VPN attiva, un resolver nella rete locale viene raggiunto fuori
  dal tunnel (lì vanno solo le domande DNS); se non ne indichi uno, KMule usa quello
  fornito dalla VPN.

## Com'è fatto

Tunnel e firewall richiedono root, KMule no. Un piccolo assistente, lo stesso
programma avviato come `kmule -vpn-helper`, gira come root e fa solo quello;
`install.sh` lo installa come servizio `kmule-vpn`, insieme a `openvpn` e
`nftables`. In un container Proxmox lo script abilita anche il dispositivo del
tunnel ([OpenVPN in LXC](https://pve.proxmox.com/wiki/OpenVPN_in_LXC)); un container
creato prima richiede `--update` e un riavvio. Per Docker usa
`docker/kmule-vpn/compose.yaml`, che aggiunge `NET_ADMIN` e `/dev/net/tun`.

## Che cosa è stato provato

Provato con due server OpenVPN 2.6 veri su una rete privata: importazione e rifiuto
di un file con uno script, tunnel su, kill switch (l'utente di KMule non raggiunge
la rete in chiaro, root sì), passaggio alla riserva quando il server principale si
ferma, ritorno dopo il tempo di stabilità, tempo raddoppiato dopo una ricaduta,
tutti i server giù, assistente fermato, VPN spenta. Non provato: un provider
commerciale, un host Proxmox vero, l'unità systemd.

## Cosa aspettarsi

La maggior parte dei provider non inoltra porte, quindi dietro di loro KMule ha ID
basso e Kad dietro firewall. Su Kad prova allora la sua porta UDP: se è aperta, gli
altri client lo raggiungono con un solo pacchetto UDP e la barra di stato dice
"raggiungibile via UDP". Altrimenti cerca un buddy, un nodo aperto che gli inoltra
le richieste di connessione, e la barra di stato lo indica quando ne ha uno. Due
nodi entrambi dietro firewall continuano a non potersi raggiungere. Ogni cambio di
tunnel cambia l'indirizzo pubblico e interrompe i trasferimenti, che poi riprendono.
La password di un profilo è in un file leggibile solo dall'utente di KMule e da
root, non cifrato.
