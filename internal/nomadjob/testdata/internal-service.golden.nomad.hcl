# Exported by Caravana.
#
# Needs: Traefik.

job "api" {
  type = "service"
  datacenters = ["*"]
  meta = {
    "caravana.app" = "api"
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
  group "grpc" {
    count = 1
    shutdown_delay = "5s"
    meta = {
      "caravana.deployment" = "d1"
      "caravana.spec" = "a314138cd4f096af"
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
      port "grpc" {
        to = 50051
      }
    }
    service {
      name = "api-grpc"
      port = "grpc"
      provider = "nomad"
      check {
        name = "health"
        type = "tcp"
        interval = "10s"
        timeout = "2s"
      }
    }
    service {
      name = "api-grpc-internal"
      port = "grpc"
      provider = "nomad"
      address_mode = "alloc"
      tags = ["caravana-place=default/production", "caravana-name=api-grpc", "caravana-name=api"]
      canary_tags = ["caravana-place=default/production", "caravana-name=api-grpc", "caravana-name=api", "caravana.canary=true"]
    }
    task "grpc" {
      driver = "docker"
      config {
        image = "ghcr.io/acme/api@sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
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
        data = "{{ if nomadVarExists \"nomad/jobs/api\" }}{{ with nomadVar \"nomad/jobs/api\" }}{{ range $s, $r := . }}{{ scratch.Set (printf \"own:%s\" $s) true }}{{ range nomadService (printf \"%s\" $r) }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} {{ $s }}\n{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ $k := printf \"n:%s\" $n }}{{ if scratch.Key $k }}{{ scratch.Set $k \"\" }}{{ else }}{{ scratch.Set $k $svc }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ if and (eq (scratch.Get (printf \"n:%s\" $n)) $svc) (not (scratch.Key (printf \"own:%s\" $n))) }}{{ range nomadService $svc }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} {{ $n }}\n{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}"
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
