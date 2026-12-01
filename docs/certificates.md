# Certificates

Every domain of an app gets an HTTPS certificate. By default it comes from Let's Encrypt, which the
installer sets up (`--acme production`), and Traefik renews it 30 days before it ends. Settings ›
Certificates offers two other ways, for an organization that must use its own certificate authority:

- **Another ACME issuer**: the same automatic certificates, from another issuer.
- **Upload a certificate**: a certificate you bought, or your company's, that you renew yourself.

Both need the installer to have run once since Caravana 034 (Traefik restarts once). Until then the page
says so.

## Another ACME issuer

Choose **Change issuer › Another ACME issuer**, then give:

| Field | |
|---|---|
| ACME directory URL | The issuer's directory. The presets fill it: Google Trust Services `https://dv.acme-v02.api.pki.goog/directory`, ZeroSSL `https://acme.zerossl.com/v2/DV90`, DigiCert `https://acme.digicert.com/v2/acme/directory/`. |
| Contact email | The issuer sends expiry notices there. |
| EAB key ID and HMAC key | The External Account Binding pair from the issuer's console. Google Trust Services, ZeroSSL and DigiCert all need one. Caravana refuses a save without it when the directory says it's required. |
| The issuer's own CA certificate | Only for an issuer whose ACME server has a certificate from a private CA (your own step-ca, for example). |

Caravana reads the directory before saving (it never registers an account: some EAB keys can be used only
once). On save, Traefik restarts once, in place: a few seconds without HTTP, this console included. Every
domain then gets a new certificate from the new issuer as it is asked for. Renewal is automatic, as with
Let's Encrypt.

The HMAC key is kept in the Nomad Variable `caravana/acme`, which only Traefik's job and Caravana read. No
page, API answer or log shows it; leave the field empty when you edit the issuer to keep it.

Each issuer keeps its account and certificates in a file of its own in Traefik's volume. **Let's Encrypt
(what the installer set)** goes back to the installer's issuer, and the certificates it had are served again
while they are valid.

### Google Cloud

Google Certificate Manager certificates can't be used: they work only on Google's load balancers and their
keys can't be exported. Google's public CA, Google Trust Services, has an ACME API: create an EAB key with
`gcloud publicca external-account-keys create`, and give its `keyId` and `b64MacKey`.

## Upload a certificate

Paste the certificate with its intermediate certificates, and its private key, in PEM. Caravana checks:

- the key is the certificate's, RSA of 2048 bits or more or ECDSA, and not encrypted
  (`openssl pkey -in key.pem -out plain.pem` decrypts one);
- the chain is complete: every intermediate up to a root is there (a private CA's root may be included);
- the certificate is valid now and has DNS names.

It answers with the names it covers, who issued it, when it ends, and whether browsers trust it (a private
CA's certificate is accepted and marked "not trusted by browsers").

Traefik serves an uploaded certificate for every name it covers within about ten seconds, with no restart,
and asks the ACME issuer for none of those names. A wildcard `*.example.com` covers `a.example.com`, not
`example.com` nor `a.b.example.com`. The console's own domain is served with an uploaded certificate that
covers it, like any other.

**Nothing renews an uploaded certificate.** Its expiry is on Domains and in Settings, and when it is inside
the warning window (Settings › Certificates › Warn when, 14 days by default) or has ended, the needs-you list
has an item for it and your notification channels get a message. Upload its replacement: a certificate with
exactly the same names replaces the earlier one. Remove a certificate to hand its names back to the ACME
issuer (or Traefik's own certificate without one).

The key is kept in a Nomad Variable under `caravana/certificates/`, which only Traefik's job and Caravana
read, and rendered into a folder of Traefik's task that Nomad's file API can't read. No page, API answer,
log or export shows it. At most 30 certificates can be uploaded.

### When a domain still shows its earlier certificate

Traefik keeps a certificate it already has. If a domain had a Let's Encrypt certificate before you uploaded
one that covers it (or was added in the few seconds before Traefik picked the upload up: upload first, then
add the domains), Traefik goes on serving and renewing the earlier one, and the uploaded certificate's row
says "Still on their earlier certificate". Press **Drop the earlier certificates** under the uploaded
certificates on Settings › Certificates. The agent on the first server removes from Traefik's store every ACME
certificate whose every name an uploaded certificate covers, and Caravana then restarts Traefik once: a few
seconds without HTTPS. The page follows it (waiting for the agent, dropping, restarting) and ends in one
sentence: the names that were dropped, or that every earlier certificate also names a host no upload covers, or
why it failed. Only names travel between the agent and Caravana, never a certificate or a key. It needs the
first server's agent to be up to date and to have reported lately; if it isn't, the page says to run the
installer on that server. The API is `POST /v1/certificates/drops` (an administrator's, 202; read it with
`GET /v1/certificates/drops/{id}`).

If Traefik obtains or renews a certificate in the seconds between the rewrite and its restart, it writes its old
store back and the drop doesn't hold: the row still lists the host after the check that follows, so press the
button again. Running the installer again on the server does the same drop and says which certificates it
dropped.

One case dropping can't fix: a service whose domains are partly covered by the upload. Traefik asks the
ACME issuer for all the names of a route together, so its certificate names the covered one too, and wins.
The uploaded certificate's row names the domain and the other names of its route. Upload a certificate that
covers every domain of the service (a bought wildcard usually also names the apex:
`example.com, *.example.com`).

## When the certificate doesn't come

Traefik orders a domain's certificate when its route appears, and not again until its configuration changes (a deploy
of any app with a domain, or Try again). An order that fails because DNS still pointed at an old server leaves the
domain on Traefik's own certificate, which browsers warn about, until then. Caravana reads the failed orders from
Traefik's log and shows them:

- The row says **certificate refused**, and its Certificate column says when: "refused 14:20 UTC". Open the row (or read
  the banner above the table) for the sentence: "Let's Encrypt refused: it couldn't connect to 203.0.113.7, the address
  DNS gave it."
- The needs-you list and your notification channels get an item (the API's kind `domain_cert_refused`) when the issuer
  refused the domain and its DNS points here: "shop: shop.example.com has no certificate: Let's Encrypt couldn't connect to …". It resolves once the
  domain has a certificate or a new order is made.
- Caravana keeps only the kind of problem, the HTTP status, the address the issuer connected to, the end of a rate limit
  and the time. It doesn't keep, show or send what the issuer wrote, which can hold a challenge token.

What the common refusals mean, and what to check (the first column is what follows the issuer's name in the
needs-you item):

| The issuer… | What happened | What to check |
| --- | --- | --- |
| couldn't connect to … | The issuer tried the address DNS gave it and nothing answered on port 80. The address in the sentence is the one it tried: it is often an old server, when the order was made before DNS was changed. | That address is this server's. Port 80 reaches this server from the internet, in your provider's firewall too. |
| couldn't look up the domain's DNS record | The issuer couldn't look the domain up. | The record exists and your DNS provider answers. |
| got its check answered by another server, or by a redirect | Something other than Traefik answered `/.well-known/acme-challenge/`: another server, a redirect to https (Always Use HTTPS, a redirect rule), or a proxy in front of this server. | Nothing in front of the host redirects that path. Behind Cloudflare, see below. |
| couldn't finish its check | The check's connection failed in TLS: something redirects http to https before Traefik. | The same redirects. |
| found a CAA record that doesn't allow it | The domain's CAA record doesn't allow this issuer. | Add the issuer to the CAA record, or remove the record. |
| is limiting this domain | The issuer allows 5 failed checks per domain an hour. | Wait for the time on the row; Try again isn't offered until then. |
| won't issue a certificate for this name | The issuer refuses the name itself. | Nothing to retry: use another name or another issuer. |
| had an error on its side | The issuer had an error. | Try again in a few minutes. |
| didn't issue a certificate, or answered with an ACME error | The log didn't say why, or the issuer answered an error Caravana has no words for. | Try again. If it repeats, Traefik's log has the full answer: on the host, `sudo caravana-nomad alloc logs -stderr -job traefik`. |

**Try again** orders the certificate again. It is on the row and in the banner, for a person who may deploy the app, and it
changes Traefik's configuration without restarting it or deploying the app. Traefik orders again a few seconds later, and
the row says "ordering again since 14:30 UTC" until the certificate arrives or the issuer refuses again. Things to
know: it makes Traefik retry **every** certificate it lacks, not only this one's, and every failed order counts against
its own domain's limit of 5 failed checks an hour, so fix the cause first, and with several refused domains fix all of
them before pressing. Orders are at least five minutes apart: pressed again within that time, the button answers the
order already made, or, when something refused it since, says to try again after the five minutes. Try again says why
it refuses when an order would change nothing: the domain already has a certificate, its DNS doesn't point here
(Caravana orders on its own once it does), its app isn't served, the installation has no issuer (`--acme none`), or the
limit holds.

Caravana also orders again by itself when a domain with no certificate has DNS that starts pointing here, at most once an
hour for each domain, so a domain added before its record existed gets its certificate soon after the record is right.
The row then says "ordering it again since 14:30 UTC, since DNS began to point here". The API has the same: `getDomain` has
`certificate.lastError`, `orderedAt` and `orderedBy`, and `orderCertificate` is Try again. Nothing needs the installer run again.

## Behind Cloudflare's proxy

A domain whose DNS answers only Cloudflare's addresses is behind Cloudflare's proxy ("orange cloud"). Once it
has a trusted certificate of its own it is **live · HTTPS** on Domains, with "Cloudflare's proxy" beside its DNS.
Before that, its row says **proxied, no certificate**, a warning: visitors reach the app through
Cloudflare while its SSL/TLS mode is Full (Cloudflare accepts Traefik's own certificate then), but Cloudflare
can't verify the connection to your server. The needs-you list and your notification channels say the same.
There are two ways to give it a certificate, and neither needs the proxy turned off. Cloudflare's menus and
limits below are Cloudflare's (*as of writing, not checked live*).

- **Let the issuer reach this host.** The issuer (Let's Encrypt unless you changed it) checks
  `http://<domain>/.well-known/acme-challenge/<token>` through Cloudflare, and Traefik answers it on port 80
  only. Set Cloudflare's SSL/TLS mode to Full, and check that nothing redirects that path to https: Always Use
  HTTPS, or a redirect rule, would. Turn Always Use HTTPS off, or add a Configuration Rule that turns it off for
  `/.well-known/acme-challenge/*`. Renewals, every 60 days, take the same path, so a redirect turned on later
  breaks the renewal, and the domain then shows **certificate expiring** before the certificate runs out. If both
  are already set, the issuer's first try may have failed before DNS pointed at the server (a domain added before its
  record existed), and Traefik doesn't order again by itself: press **Try again** on the row (see
  [When the certificate doesn't come](#when-the-certificate-doesnt-come)). If the issuer said why it refused, the row
  says that too.
- **Upload a Cloudflare origin certificate.** In Cloudflare, SSL/TLS › Origin Server makes a certificate for
  your zone (`example.com, *.example.com` by default) that lasts up to fifteen years. Upload it here (see above),
  then set the SSL/TLS mode to Full (strict). Browsers don't trust an origin certificate, so it is marked "not
  trusted by browsers" and the domain needs the proxy to stay on; the issuer isn't involved, for those names or
  their renewals. Once Traefik serves it, the row is **live · HTTPS** and its certificate column says "uploaded:".

A zone connected under Settings › DNS providers whose records are proxied is the same case.

## Several servers

Traefik runs on the first server only, and so do its certificates. Nothing changes on joined servers.
