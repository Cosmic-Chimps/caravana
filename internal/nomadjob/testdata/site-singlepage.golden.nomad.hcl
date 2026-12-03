# Exported by Caravana.
#
# Needs: Traefik.

job "landing" {
  type = "service"
  datacenters = ["*"]
  meta = {
    "caravana.app" = "landing"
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
      "caravana.spec" = "99cb0704d9e16266"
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
      name = "landing-web"
      port = "http"
      provider = "nomad"
      tags = ["traefik.enable=true", "traefik.http.routers.landing-web.rule=Host(`landing.example.com`)", "traefik.http.routers.landing-web.entrypoints=websecure", "traefik.http.routers.landing-web.tls=true", "traefik.http.routers.landing-web.middlewares=landing-web-retry", "traefik.http.middlewares.landing-web-retry.retry.attempts=3", "traefik.http.services.landing-web.loadbalancer.healthcheck.path=/.well-known/caravana-health", "traefik.http.services.landing-web.loadbalancer.healthcheck.interval=10s", "traefik.http.services.landing-web.loadbalancer.healthcheck.timeout=2s"]
      canary_tags = ["caravana.canary=true"]
      check {
        name = "health"
        type = "http"
        path = "/.well-known/caravana-health"
        interval = "10s"
        timeout = "2s"
      }
    }
    service {
      name = "landing-web-internal"
      port = "http"
      provider = "nomad"
      address_mode = "alloc"
      tags = ["caravana-place=default/production", "caravana-name=landing-web", "caravana-name=landing"]
      canary_tags = ["caravana-place=default/production", "caravana-name=landing-web", "caravana-name=landing", "caravana.canary=true"]
    }
    task "web" {
      driver = "docker"
      config {
        image = "caddy@sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
        mount {
          readonly = true
          source = "local/caravana-files/0"
          target = "/etc/caddy/Caddyfile"
          type = "bind"
        }
      }
      resources {
        cpu = 100
        memory = 64
        memory_max = 256
      }
      template {
        data = <<EOT
{
	admin off
	auto_https off
	persist_config off
}

:80 {
	root * /alloc/data/site
	encode zstd gzip
	handle /.well-known/caravana-health {
		respond 200
	}
	handle {
		try_files {path} {path}/ /index.html
		file_server
	}
	handle_errors 404 {
		rewrite * /404.html
		file_server
	}
}
EOT
        destination = "local/caravana-files/0"
        change_mode = "noop"
        perms = "0644"
        left_delimiter = "[[cv0"
        right_delimiter = "cv0]]"
      }
    }
    task "caravana-site" {
      driver = "docker"
      lifecycle {
        hook = "prestart"
        sidecar = false
      }
      config {
        args = ["[ -n \"$DATA\" ] || DATA=/alloc/data\n[ -n \"$SITE_ENV_FILE\" ] || SITE_ENV_FILE=/secrets/site.env\n\nfail() {\n  echo \"caravana-site: $1\" >&2\n  exit 1\n}\n\nsha=$SITE_ARCHIVE\ncase \"$sha\" in\n  ''|*[!0-9a-f]*) fail \"the site's checksum is not a SHA-256\" ;;\nesac\n[ \"$(printf '%s' \"$sha\" | wc -c | tr -d ' ')\" = 64 ] || fail \"the site's checksum is not a SHA-256\"\n\n# The destination's settings. A damaged file ends a subshell first, so the script stops with a line of its own.\n( . \"$SITE_ENV_FILE\" ) > /dev/null 2>&1 || fail \"the site's storage settings are missing or unreadable\"\nset -a\n. \"$SITE_ENV_FILE\"\nset +a\n[ -n \"$SITE_PATH\" ] || fail \"the site has no storage path\"\n\narchive=\"$DATA/caravana-site.tar.gz\"\nrm -f \"$archive\"\ntimeout 300 rclone copyto \"site:$SITE_PATH/$sha.tar.gz\" \"$archive\" > /dev/null 2>&1 || {\n  status=$?\n  rm -f \"$archive\"\n  fail \"the download of the site failed (exit status $status)\"\n}\n\ngot=$(sha256sum \"$archive\" 2> /dev/null)\nset -- $got\n[ \"$1\" = \"$sha\" ] || {\n  rm -f \"$archive\"\n  fail \"the downloaded site does not match its checksum\"\n}\n\nrm -rf \"$DATA/site.new\" \"$DATA/site\"\nmkdir -p \"$DATA/site.new\" || fail \"the folder for the site can't be made\"\ntar -xzf \"$archive\" -C \"$DATA/site.new\" > /dev/null 2>&1 || {\n  rm -rf \"$DATA/site.new\" \"$archive\"\n  fail \"unpacking the site failed\"\n}\nmv \"$DATA/site.new\" \"$DATA/site\" || fail \"the unpacked site can't be put in place\"\nrm -f \"$archive\"\necho \"caravana-site: serving the site $sha\"\n"]
        cap_add = ["chown", "dac_override", "fowner", "fsetid"]
        cap_drop = ["all"]
        entrypoint = ["/bin/sh", "-c"]
        image = "rclone/rclone@sha256:7cbeec24a44f206067597c0368be4de90ae19a64d5113c7d1938bd737a81e466"
        pids_limit = 1024
        security_opt = ["no-new-privileges"]
      }
      env = {
        "SITE_ARCHIVE" = "abababababababababababababababababababababababababababababababab"
      }
      resources {
        cpu = 50
        memory = 64
        memory_max = 256
      }
      template {
        data = "{{ with nomadVar \"nomad/jobs/landing/web/caravana-site\" }}{{ range .Tuples }}{{ .K }}='{{ .V | replaceAll \"'\" \"'\\\\''\" }}'\n{{ end }}{{ end }}"
        destination = "secrets/site.env"
        env = false
        change_mode = "noop"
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
        data = "{{ if nomadVarExists \"nomad/jobs/landing\" }}{{ with nomadVar \"nomad/jobs/landing\" }}{{ range $s, $r := . }}{{ scratch.Set (printf \"own:%s\" $s) true }}{{ range nomadService (printf \"%s\" $r) }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} {{ $s }}\n{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ $k := printf \"n:%s\" $n }}{{ if scratch.Key $k }}{{ scratch.Set $k \"\" }}{{ else }}{{ scratch.Set $k $svc }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ if and (eq (scratch.Get (printf \"n:%s\" $n)) $svc) (not (scratch.Key (printf \"own:%s\" $n))) }}{{ range nomadService $svc }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} {{ $n }}\n{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}"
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
