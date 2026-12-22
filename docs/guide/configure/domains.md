# Domains and HTTPS

A domain is a public host name that reaches one service of an app. Caravana routes it through Traefik,
gets and renews its HTTPS certificate, and shows you what state it is in. You manage domains in two
places that draw the same rows:

- **Domains** in the sidebar (under **Configure**), which lists every domain of every app you may see, with
  a project and app filter.
- An app's own page: **Configure › Domains** (the **Overview** section has a **Manage domains** button for it), which lists
  only that app's domains.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/domains-dark.png">
  <img alt="The Domains page: a table of domains with a status pill, the app each one goes to and its certificate, and the Add a domain panel below." src="../../images/domains-light.png" width="760">
</picture>

## Add a domain

1. Open **Domains** (or the app's Domains page) and find **Add a domain**.
2. Type the **Domain**, for example `shop.example.com`. Capital letters are lowercased.
3. Choose where it **Sends traffic to**: an app, and a service when the app has several. A service's
   port is set on **Configure › Source** (**Container port**); every domain of a service goes to the same port. If a
   service has several ports, Source has a **Domains go to** select to pick which. For an app made from a Compose file
   the ports are the file's. A service built from Git has no port field in the console: its port is set when the
   app is made, or through the API.
4. Optionally set a **Path**, such as `/api`. Only requests under that path reach the app, and the path is kept
   (it is not stripped).
5. Create the DNS record the panel shows, where you manage DNS for the domain: **Type** `A` (and `AAAA` when
   the server has a public IPv6 address), **Name** the host (`@` for the root, or the first label of a
   subdomain), **Value** the server's public address.
6. Press **Check now**. Under **Check** the panel shows two lines, each with a reason under it:
   `DNS points at caravana` once the record is right, and **HTTPS certificate** (`issued after you add it` for a new domain whose DNS is already here, `ordered once DNS points here` for one whose DNS isn't, when the server gets its certificates from an issuer).
7. Press **Add domain and deploy**.

Adding a domain is a deploy of the app, like any change to its definition: you land on the **Deployments**
tab. The domain starts answering once the new copies are healthy. You may add a domain before its DNS record
is in place; the row then says what is missing.

If the domain is under a zone you connected to Cloudflare, you do not create the record: Caravana makes it
when you add the domain. See [DNS providers](../../dns-providers.md).

A domain can be refused when it is already used by another app ("`shop.example.com` is already a domain of
`api`. Remove it there first."), or when it is the console's own address ("an app can't use it, or the console
would stop answering"). A host must be a lowercase host name with no final dot.

## Certificates

HTTPS certificates are automatic. By default they come from Let's Encrypt through Traefik: Traefik orders the
certificate when the domain's route appears (when the app is deployed with it), and the certificate usually arrives
within a minute. A failed order isn't tried again until Traefik's configuration changes: see
[When the certificate doesn't come](../../certificates.md#when-the-certificate-doesnt-come).
It is renewed 30 days before it ends. This needs the domain's DNS to point at the server and port 80 to reach
it. A different ACME issuer, or a certificate you upload yourself, is set under **Settings › Certificates**;
see [Certificates](../../certificates.md). On an installation made with `--acme none` the issuer cannot be set
there: upload a certificate in **Settings › Certificates**, or run the installer again with `--acme production`
and then choose the issuer there.

## The states of a domain

Each row has a status pill. The first row that needs you opens by itself. Caravana checks every domain every 15
minutes, and every minute while a Domains page is open; **Check again** checks at once.
The DNS check asks the server's own resolver and two public ones, `1.1.1.1` and `8.8.8.8`; on a network that can't
reach them, see [DNS resolvers](../host/outbound.md#dns-resolvers).

| Pill | What it means | What to do |
| --- | --- | --- |
| **live · HTTPS** | DNS points here and a certificate is issued. | Nothing. |
| **getting certificate** | DNS points here and Caravana is waiting for the issuer, who usually answers within a minute. When it has answered no, the row turns into **certificate refused**. | Wait. If it lasts, check that port 80 reaches the server. |
| **no DNS record** | The name has no record yet. | Add the record the row shows, then **Check again**. |
| **DNS points elsewhere** | The record points at an address that is not this server, so no certificate can be got and visitors do not reach the app. The row shows what DNS says **now** and what it **should be**. | Change the record to the address shown. |
| **certificate refused** | DNS points here, but the certificate issuer refused the order. The row says when ("refused 14:20 UTC") and, opened, why ("Let's Encrypt refused: it couldn't connect to 203.0.113.7, the address DNS gave it"). Traefik doesn't order again by itself ([why](../../certificates.md#when-the-certificate-doesnt-come)), so the domain stays on Traefik's own certificate. | Fix what the row says, then press **Try again**. See below. |
| **proxied, no certificate** | DNS answers only Cloudflare's addresses and the domain has no certificate of its own yet. Visitors reach the app through Cloudflare in its Full mode, but Cloudflare can't verify the connection to this server. | Let the issuer reach the server, or upload a Cloudflare origin certificate (see below). |
| **DNS points elsewhere**, and "points here and at …" | DNS answers this server's address and another one: some visitors reach the other host. | Remove the old record shown (an old `A` beside the new one, or an `AAAA` to another server). |
| **certificate expiring** | The certificate is near its end and has not been renewed. Let's Encrypt renews 30 days before the end, so a renewal has been failing. | Check that DNS points here and that port 80 reaches the server. For an uploaded certificate, upload a replacement. |
| **Traefik's own certificate** | Traefik serves the domain with its own certificate, so browsers will warn. This is what an installation without an ACME issuer does. | Set an issuer, or upload a certificate, in **Settings › Certificates**. |
| **redirects to …** | This is the `www` or apex name that redirects to its pair (see below). | Change it on the pair's row. |
| **not deployed** or **app stopped** | Nothing is deployed yet, or the app is stopped, so nothing serves the domain. | Deploy the app, or start it. |
| **couldn't check** / **not checked yet** | The check could not tell: the resolvers did not answer, or Traefik did not present a certificate; or no check has run yet. | **Check again**. |

Press a row to open it: it shows the sentence for its state, the certificate (issuer, when it renews and
when it ends), the DNS answer, the router name, and when it was last checked.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../../images/app-domains-dark.png">
  <img alt="An app's Domains page: its domains as rows with their state, and the Options column of an open row with Team only, the www redirect and the path." src="../../images/app-domains-light.png" width="760">
</picture>

### A domain behind a proxying CDN

If DNS answers addresses that belong to a proxy in front of your server, such as Cloudflare's proxy, the
domain is not "pointing elsewhere" once a trusted certificate exists for it: that certificate proves the
issuer reached your server. The row is then **live · HTTPS** and its DNS fact adds "Cloudflare's proxy" (or "a
proxy or CDN in front of this host"). Before the first certificate, the **Add** panel says the DNS "points at
Cloudflare's proxy", that this works when Cloudflare forwards to this server, and that the certificate is
checked after the deploy; once added, the row says what to do (below). A mix of this server's address and an address that is neither this server's nor a
proxy's is not treated as a proxy: it stays **DNS points elsewhere**.

### When the issuer refuses

Caravana reads why an order failed from Traefik's log. A domain whose DNS points here and whose order was refused
shows **certificate refused**, with a banner above the table and an item in the needs-you list, which your notification
channels send too. The sentence says the reason in plain words, for example "Let's Encrypt refused: it couldn't connect to
203.0.113.7, the address DNS gave it" (often an old server, when the order was made before DNS was changed). Check
that DNS points here and that nothing in front of the host redirects `/.well-known/acme-challenge/`, then press
**Try again** (for a person who may deploy the app). Traefik orders again a few seconds later without restarting, and the
row says "ordering again since" until the certificate arrives. Try again makes Traefik retry every certificate it lacks,
and each of the failed orders it causes counts against its own domain's limit (the issuer allows 5 failed checks per
domain an hour), so with several refused domains fix all of them before pressing. Orders are at least five minutes
apart. While the issuer limits a domain, the row says when to try again.

You don't have to press it when DNS was the cause: Caravana orders again by itself once DNS starts pointing here, at most
once an hour for a domain. The **Add** panel says this too: a domain whose DNS isn't here yet is "ordered once DNS points
here". [Certificates](../../certificates.md#when-the-certificate-doesnt-come) lists what each reason means.

### Behind Cloudflare's proxy, with no certificate yet

Before that first certificate, a domain behind Cloudflare's proxy is **proxied, no certificate**, a
warning. Open its row for the two ways to give it one; neither turns the proxy off. Cloudflare's settings named
here are Cloudflare's (*as of writing, not checked live*).

- **Let the issuer reach this server.** Set Cloudflare's SSL/TLS mode to Full, and check that nothing redirects
  `http://<domain>/.well-known/acme-challenge/` to https (Always Use HTTPS, or a redirect rule): Let's Encrypt
  (or your own issuer) checks that address, and Traefik answers it on port 80 only. Renewals take the same path.
  If both are already set, the first try may have failed before DNS pointed here, and Traefik doesn't try again on
  its own: press **Try again** on the row.
- **Upload a Cloudflare origin certificate** that covers the domain in **Settings › Certificates**, then set the
  SSL/TLS mode to Full (strict). It lasts for years and needs no issuer, as long as the proxy stays on. The row
  is then **live · HTTPS**, and its certificate says "uploaded:".

[Certificates](../../certificates.md#behind-cloudflares-proxy) has the details.

## Options of a domain

Open a domain's row to see **Options**. Changing them and pressing **Save and deploy** deploys the app. A
domain with an option gets a router of its own, so the option applies to that domain and not to the others of
the same service.

- **Force HTTPS.** Always on, for every domain, and not switchable: plain HTTP requests are redirected to HTTPS.
- **Team only (a shared password).** Puts HTTP basic authentication in front of the domain. The user name is
  `team`. Caravana makes a password when you turn it on and shows it **once**, on the page that answers the
  save; it keeps only a hash and cannot show it again. A password that was shown stays, even when that deploy
  fails: the next deploy uses it and shows nothing new. **New password** (then **Make a new password**) replaces
  it: the old one stops working at once and the new one is shown once. When Nomad can't take the new password, the
  page says "Nomad couldn't keep the new password, so the old one still works." When Nomad doesn't answer in time,
  Caravana looks whether it took the password: if it did, the password is shown as usual. If it didn't, or Caravana
  can't tell, the page says "Nomad didn't answer in time, so the old password may no longer work. Make a new password
  again." The old password stays: Caravana writes it back to Nomad in the background, trying for up to about two
  minutes, and it may not work until then. Or make a new password again.
- **Redirect `example.com` here** / **Redirect `www.example.com` here.** Makes this domain the target of its
  pair: for an apex such as `example.com` the pair is `www.example.com`, and for a `www.` host the pair is the
  name without it. One certificate covers both names, and the pair is redirected to the same path on this host
  (permanently; with status 301 for a `GET` and 308 for other methods). For visitors to reach the pair, its
  own DNS record must point here too. The switch is drawn for an apex or a `www.` host, the only hosts that have a pair; a host with more than
  one dot that is not `www.` has none. Saving it is refused when the pair is already a domain of the app.
- **Path.** Limits the domain to URLs under a prefix (up to 200 bytes, starting with `/`).

To remove a domain press **Remove…**, then **Remove and deploy**: the app stops answering on it once the new
copies are healthy.

## DNS records made for you

If you connected the zone to Cloudflare under **Settings › DNS providers**, adding a domain under that zone
makes its `A`/`AAAA` records, and the domain's row says "DNS record · made by Caravana in `example.com`
(Cloudflare, direct)" (or "proxied"). If a record already exists and points somewhere else, the add is refused
("already has a record at Cloudflare pointing at …"). See [DNS providers](../../dns-providers.md).

## Problems on the needs-you list

Two domain problems reach the needs-you list on the Apps home, and the notification channels:

- "**`shop.example.com`** points at **`203.0.113.9`**, which isn't this host." (or "points here and at …: remove
  the record to …", or "points at another host") for **DNS points elsewhere**.
- "the certificate for **`shop.example.com`** expires in 6 days and hasn't been renewed." for **certificate
  expiring**. Warning starts 14 days before the end unless you changed it in **Settings › Certificates**.

An uploaded certificate that is near its end has its own item; see [Certificates](../../certificates.md).
See [Monitoring and the needs-you list](../operate/monitoring.md) and [Notifications](../operate/notifications.md).

## Next

- [Certificates](../../certificates.md)
- [DNS providers](../../dns-providers.md)
- [Projects and environments](../operate/projects.md): domains are per app, and a copy of an app starts with none
