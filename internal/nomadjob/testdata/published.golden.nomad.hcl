# Exported by Caravana.
#
# Needs: Traefik.

job "calls" {
  type = "service"
  datacenters = ["*"]
  meta = {
    "caravana.app" = "calls"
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
  group "turn" {
    count = 1
    shutdown_delay = "5s"
    meta = {
      "caravana.deployment" = "d1"
      "caravana.spec" = "c7a27f6205ac04a9"
    }
    update {
      canary = 0
      auto_promote = false
    }
    disconnect {
      lost_after = "5m0s"
      replace = false
      reconcile = "keep_original"
    }
    network {
      mode = "bridge"
      port "http" {
        to = 8080
      }
      port "turn" {
        static = 3478
        to = 3478
        host_network = "public"
      }
      port "relay" {
        static = 7882
        to = 7882
        host_network = "public"
      }
    }
    service {
      name = "calls-turn"
      port = "http"
      provider = "nomad"
      check {
        name = "health"
        type = "http"
        path = "/healthz"
        interval = "10s"
        timeout = "2s"
      }
    }
    service {
      name = "calls-turn-internal"
      port = "http"
      provider = "nomad"
      address_mode = "alloc"
      tags = ["caravana-place=default/production", "caravana-name=calls-turn"]
      canary_tags = ["caravana-place=default/production", "caravana-name=calls-turn", "caravana.canary=true"]
    }
    task "turn" {
      driver = "docker"
      config {
        image = "ghcr.io/acme/turn@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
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
        data = "{{ if nomadVarExists \"nomad/jobs/calls\" }}{{ with nomadVar \"nomad/jobs/calls\" }}{{ range $s, $r := . }}{{ scratch.Set (printf \"own:%s\" $s) true }}{{ range nomadService (printf \"%s\" $r) }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} {{ $s }}\n{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ $k := printf \"n:%s\" $n }}{{ if scratch.Key $k }}{{ scratch.Set $k \"\" }}{{ else }}{{ scratch.Set $k $svc }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ if and (eq (scratch.Get (printf \"n:%s\" $n)) $svc) (not (scratch.Key (printf \"own:%s\" $n))) }}{{ range nomadService $svc }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} {{ $n }}\n{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}"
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
  group "web" {
    count = 1
    shutdown_delay = "5s"
    meta = {
      "caravana.deployment" = "d1"
      "caravana.spec" = "34ecf95f1ffd83a8"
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
        to = 3000
      }
    }
    service {
      name = "calls-web"
      port = "http"
      provider = "nomad"
      tags = ["traefik.enable=true", "traefik.http.routers.calls-web.rule=Host(`calls.example.com`)", "traefik.http.routers.calls-web.entrypoints=websecure", "traefik.http.routers.calls-web.tls=true", "traefik.http.routers.calls-web.middlewares=calls-web-retry", "traefik.http.middlewares.calls-web-retry.retry.attempts=3", "traefik.http.services.calls-web.loadbalancer.healthcheck.path=/", "traefik.http.services.calls-web.loadbalancer.healthcheck.interval=10s", "traefik.http.services.calls-web.loadbalancer.healthcheck.timeout=2s"]
      canary_tags = ["caravana.canary=true"]
      check {
        name = "health"
        type = "http"
        path = "/"
        interval = "10s"
        timeout = "2s"
      }
    }
    service {
      name = "calls-web-internal"
      port = "http"
      provider = "nomad"
      address_mode = "alloc"
      tags = ["caravana-place=default/production", "caravana-name=calls-web"]
      canary_tags = ["caravana-place=default/production", "caravana-name=calls-web", "caravana.canary=true"]
    }
    task "web" {
      driver = "docker"
      config {
        image = "ghcr.io/acme/web@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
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
        data = "{{ if nomadVarExists \"nomad/jobs/calls\" }}{{ with nomadVar \"nomad/jobs/calls\" }}{{ range $s, $r := . }}{{ scratch.Set (printf \"own:%s\" $s) true }}{{ range nomadService (printf \"%s\" $r) }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} {{ $s }}\n{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ $k := printf \"n:%s\" $n }}{{ if scratch.Key $k }}{{ scratch.Set $k \"\" }}{{ else }}{{ scratch.Set $k $svc }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ if and (eq (scratch.Get (printf \"n:%s\" $n)) $svc) (not (scratch.Key (printf \"own:%s\" $n))) }}{{ range nomadService $svc }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} {{ $n }}\n{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}"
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
