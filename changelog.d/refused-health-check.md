### Changed
- **A health check refused because the app listens only on localhost now says so.** Dev servers (Vite, Astro,
  Next dev, Flask's default) listen on 127.0.0.1, which a copy's health check can't reach, so the deploy failed
  with only Nomad's "unhealthy allocations". When a rollout fails and the service's check last got a refused
  connection, the deployment's error adds: "The app refused connections on port 8080: it may be listening only on
  localhost, or not listening yet. Make it listen on 0.0.0.0", naming a start flag for the common dev servers
  (`vite --host`, `next dev -H 0.0.0.0`, `flask run --host=0.0.0.0`) and `HOST=0.0.0.0` for servers that read
  it. The console draws that advice on its own line after Nomad's words. The Running tab marks such an unhealthy
  copy "refused connections" and says the same under the table, and the API's copies have `refusedConnections`
  (0.73.0).
