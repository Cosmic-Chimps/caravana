# Exported by Caravana.
#
# Needs: Traefik.

job "shop" {
  type = "service"
  datacenters = ["*"]
  meta = {
    "caravana.app" = "shop"
  }
  update {
    max_parallel = 1
    health_check = "checks"
    min_healthy_time = "10s"
    healthy_deadline = "3m0s"
    progress_deadline = "10m0s"
    auto_revert = true
    auto_promote = true
  }
  group "web" {
    count = 1
    shutdown_delay = "5s"
    meta = {
      "caravana.deployment" = "d1"
      "caravana.spec" = "2085427cc22499c3"
    }
    update {
      canary = 1
    }
    disconnect {
      lost_after = "5m0s"
      replace = true
      reconcile = "keep_original"
    }
    network {
      mode = "bridge"
      port "http" {
        to = 80
      }
    }
    service {
      name = "shop-web"
      port = "http"
      provider = "nomad"
      tags = ["traefik.enable=true", "traefik.http.routers.shop-web.rule=Host(`plain.example.com`)", "traefik.http.routers.shop-web.entrypoints=websecure", "traefik.http.routers.shop-web.tls=true", "traefik.http.routers.shop-web.tls.certresolver=letsencrypt", "traefik.http.routers.shop-web.middlewares=shop-web-retry", "traefik.http.routers.shop-web-d0c43d38.rule=Host(`api.example.com`) && PathPrefix(`/api`)", "traefik.http.routers.shop-web-d0c43d38.entrypoints=websecure", "traefik.http.routers.shop-web-d0c43d38.tls=true", "traefik.http.routers.shop-web-d0c43d38.tls.certresolver=letsencrypt", "traefik.http.routers.shop-web-d0c43d38.middlewares=shop-web-retry", "traefik.http.routers.shop-web-a379a6f6.rule=Host(`example.com`) || Host(`www.example.com`)", "traefik.http.routers.shop-web-a379a6f6.entrypoints=websecure", "traefik.http.routers.shop-web-a379a6f6.tls=true", "traefik.http.routers.shop-web-a379a6f6.tls.certresolver=letsencrypt", "traefik.http.routers.shop-web-a379a6f6.middlewares=shop-web-a379a6f6-www,shop-web-retry", "traefik.http.middlewares.shop-web-a379a6f6-www.redirectregex.regex=^https://www[.]example[.]com(:[0-9]+)?/(.*)", "traefik.http.middlewares.shop-web-a379a6f6-www.redirectregex.replacement=https://example.com$1/$2", "traefik.http.middlewares.shop-web-a379a6f6-www.redirectregex.permanent=true", "traefik.http.routers.shop-web-dedd938e.rule=Host(`team.example.com`)", "traefik.http.routers.shop-web-dedd938e.entrypoints=websecure", "traefik.http.routers.shop-web-dedd938e.tls=true", "traefik.http.routers.shop-web-dedd938e.tls.certresolver=letsencrypt", "traefik.http.routers.shop-web-dedd938e.middlewares=shop-web-dedd938e-auth@file,shop-web-retry", "traefik.http.middlewares.shop-web-retry.retry.attempts=3", "traefik.http.services.shop-web.loadbalancer.healthcheck.path=/health", "traefik.http.services.shop-web.loadbalancer.healthcheck.interval=10s", "traefik.http.services.shop-web.loadbalancer.healthcheck.timeout=2s"]
      canary_tags = ["caravana.canary=true"]
      check {
        name = "health"
        type = "http"
        path = "/health"
        interval = "10s"
        timeout = "2s"
      }
    }
    service {
      name = "shop-web-internal"
      port = "http"
      provider = "nomad"
      address_mode = "alloc"
      tags = ["caravana-place=default/production", "caravana-name=shop-web", "caravana-name=shop"]
      canary_tags = ["caravana-place=default/production", "caravana-name=shop-web", "caravana-name=shop", "caravana.canary=true"]
    }
    task "web" {
      driver = "docker"
      config {
        image = "traefik/whoami@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
      }
      resources {
        cpu = 100
        memory = 64
        memory_max = 256
      }
    }
    task "names" {
      driver = "docker"
      kill_timeout = "1s"
      lifecycle {
        hook = "prestart"
        sidecar = true
      }
      config {
        args = ["-c", "[ -f /local/base ] || cp /etc/hosts /local/base\ncat /local/base /local/names > /etc/hosts\ntrap 'exit 0' TERM INT\nwhile :; do sleep 3600 & wait $!; done\n"]
        cap_drop = ["all"]
        command = "/bin/sh"
        image = "busybox@sha256:bdf57e528e45e4433820e045b29b4597825a1c9e38353532d90a01445013f82e"
        pids_limit = 1024
        security_opt = ["no-new-privileges"]
      }
      resources {
        cpu = 20
        memory = 16
      }
      template {
        data = "{{ if nomadVarExists \"nomad/jobs/shop\" }}{{ with nomadVar \"nomad/jobs/shop\" }}{{ range $s, $r := . }}{{ scratch.Set (printf \"own:%s\" $s) true }}{{ range nomadService (printf \"%s\" $r) }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} {{ $s }}\n{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ $k := printf \"n:%s\" $n }}{{ if scratch.Key $k }}{{ scratch.Set $k \"\" }}{{ else }}{{ scratch.Set $k $svc }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ if and (eq (scratch.Get (printf \"n:%s\" $n)) $svc) (not (scratch.Key (printf \"own:%s\" $n))) }}{{ range nomadService $svc }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} {{ $n }}\n{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}"
        destination = "local/names"
        change_mode = "script"
        change_script {
          command = "/bin/sh"
          args = ["-c", "cat /local/base /local/names > /etc/hosts"]
          timeout = "5s"
          fail_on_error = false
        }
      }
    }
  }
}
