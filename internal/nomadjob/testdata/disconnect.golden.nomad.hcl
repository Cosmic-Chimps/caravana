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
      "caravana.spec" = "808ff81fcbff853e"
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
      name = "shop-web"
      port = "http"
      provider = "nomad"
      tags = ["traefik.enable=true", "traefik.http.routers.shop-web.rule=Host(`shop.example.com`)", "traefik.http.routers.shop-web.entrypoints=websecure", "traefik.http.routers.shop-web.tls=true", "traefik.http.routers.shop-web.middlewares=shop-web-retry", "traefik.http.middlewares.shop-web-retry.retry.attempts=3", "traefik.http.services.shop-web.loadbalancer.healthcheck.path=/up", "traefik.http.services.shop-web.loadbalancer.healthcheck.interval=15s", "traefik.http.services.shop-web.loadbalancer.healthcheck.timeout=3s"]
      canary_tags = ["caravana.canary=true"]
      check {
        name = "health"
        type = "http"
        path = "/up"
        interval = "15s"
        timeout = "3s"
      }
    }
    service {
      name = "shop-web-internal"
      port = "http"
      provider = "nomad"
      address_mode = "alloc"
      tags = ["caravana-place=default/production", "caravana-name=shop-web"]
      canary_tags = ["caravana-place=default/production", "caravana-name=shop-web", "caravana.canary=true"]
    }
    task "web" {
      driver = "docker"
      config {
        image = "ghcr.io/acme/web@sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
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
        command = "/bin/sh"
        image = "busybox@sha256:bdf57e528e45e4433820e045b29b4597825a1c9e38353532d90a01445013f82e"
      }
      resources {
        cpu = 20
        memory = 16
      }
      template {
        data = "{{ range nomadService \"shop-web-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} web\n{{ end }}{{ end }}{{ range nomadService \"shop-api-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} api\n{{ end }}{{ end }}{{ range nomadService \"shop-db-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} db\n{{ end }}{{ end }}{{ range nomadService \"shop-turn-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} turn\n{{ end }}{{ end }}{{ range nomadService \"shop-legacy-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} legacy\n{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ $k := printf \"n:%s\" $n }}{{ if scratch.Key $k }}{{ scratch.Set $k \"\" }}{{ else }}{{ scratch.Set $k $svc }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ if and (eq (scratch.Get (printf \"n:%s\" $n)) $svc) (ne $n \"web\") (ne $n \"api\") (ne $n \"db\") (ne $n \"turn\") (ne $n \"legacy\") }}{{ range nomadService $svc }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} {{ $n }}\n{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}"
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
  group "api" {
    count = 1
    shutdown_delay = "5s"
    meta = {
      "caravana.deployment" = "d1"
      "caravana.spec" = "56ef8e5ed99a15ec"
    }
    update {
      canary = 1
    }
    disconnect {
      lost_after = "2m0s"
      replace = true
      reconcile = "keep_original"
    }
    network {
      mode = "bridge"
      port "http" {
        to = 8080
      }
    }
    service {
      name = "shop-api"
      port = "http"
      provider = "nomad"
      tags = ["traefik.enable=true", "traefik.http.routers.shop-api.rule=Host(`api.example.com`)", "traefik.http.routers.shop-api.entrypoints=websecure", "traefik.http.routers.shop-api.tls=true", "traefik.http.routers.shop-api.middlewares=shop-api-retry", "traefik.http.middlewares.shop-api-retry.retry.attempts=3", "traefik.http.services.shop-api.loadbalancer.healthcheck.path=/healthz", "traefik.http.services.shop-api.loadbalancer.healthcheck.interval=10s", "traefik.http.services.shop-api.loadbalancer.healthcheck.timeout=2s"]
      canary_tags = ["caravana.canary=true"]
      check {
        name = "health"
        type = "http"
        path = "/healthz"
        interval = "10s"
        timeout = "2s"
      }
    }
    service {
      name = "shop-api-internal"
      port = "http"
      provider = "nomad"
      address_mode = "alloc"
      tags = ["caravana-place=default/production", "caravana-name=shop-api"]
      canary_tags = ["caravana-place=default/production", "caravana-name=shop-api", "caravana.canary=true"]
    }
    task "api" {
      driver = "docker"
      config {
        image = "ghcr.io/acme/api@sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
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
        command = "/bin/sh"
        image = "busybox@sha256:bdf57e528e45e4433820e045b29b4597825a1c9e38353532d90a01445013f82e"
      }
      resources {
        cpu = 20
        memory = 16
      }
      template {
        data = "{{ range nomadService \"shop-web-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} web\n{{ end }}{{ end }}{{ range nomadService \"shop-api-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} api\n{{ end }}{{ end }}{{ range nomadService \"shop-db-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} db\n{{ end }}{{ end }}{{ range nomadService \"shop-turn-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} turn\n{{ end }}{{ end }}{{ range nomadService \"shop-legacy-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} legacy\n{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ $k := printf \"n:%s\" $n }}{{ if scratch.Key $k }}{{ scratch.Set $k \"\" }}{{ else }}{{ scratch.Set $k $svc }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ if and (eq (scratch.Get (printf \"n:%s\" $n)) $svc) (ne $n \"web\") (ne $n \"api\") (ne $n \"db\") (ne $n \"turn\") (ne $n \"legacy\") }}{{ range nomadService $svc }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} {{ $n }}\n{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}"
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
  group "db" {
    count = 1
    shutdown_delay = "5s"
    meta = {
      "caravana.deployment" = "d1"
      "caravana.spec" = "a89a64c7ae232cac"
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
      port "pg" {
        to = 5432
      }
    }
    volume "data" {
      type = "host"
      source = "shop_data"
      access_mode = "single-node-single-writer"
      attachment_mode = "file-system"
    }
    service {
      name = "shop-db"
      port = "pg"
      provider = "nomad"
      check {
        name = "health"
        type = "tcp"
        interval = "10s"
        timeout = "2s"
      }
    }
    service {
      name = "shop-db-internal"
      port = "pg"
      provider = "nomad"
      address_mode = "alloc"
      tags = ["caravana-place=default/production", "caravana-name=shop-db"]
      canary_tags = ["caravana-place=default/production", "caravana-name=shop-db", "caravana.canary=true"]
    }
    task "db" {
      driver = "docker"
      kill_timeout = "30s"
      config {
        image = "postgres@sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
      }
      resources {
        cpu = 100
        memory = 64
        memory_max = 256
      }
      volume_mount {
        volume = "data"
        destination = "/var/lib/postgresql/data"
        read_only = false
      }
    }
    task "caravana-volumes" {
      driver = "docker"
      lifecycle {
        hook = "prestart"
        sidecar = false
      }
      config {
        args = ["[ -n \"$ROOT\" ] || ROOT=/caravana-volumes\n[ -n \"$DATA\" ] || DATA=/alloc/data/caravana\n[ -n \"$REQUEST_FILE\" ] || REQUEST_FILE=/local/request.env\n[ -n \"$DEST_FILE\" ] || DEST_FILE=/secrets/destination.env\n\n# One \"<volume> <kilobytes>\" line for each volume, replaced as a whole so\n# Caravana never reads half a file.\nmeasure_sizes() {\n  mkdir -p \"$DATA\" || return 0\n  : > \"$DATA/.sizes.tmp\" || return 0\n  for dir in \"$ROOT\"/*; do\n    [ -d \"$dir\" ] || continue\n    echo \"$(basename \"$dir\") $(kb_of \"$dir\")\" >> \"$DATA/.sizes.tmp\"\n  done\n  mv \"$DATA/.sizes.tmp\" \"$DATA/sizes\"\n}\n\n# kb_of <dir> prints the kilobytes the directory holds.\nkb_of() {\n  kb=$(du -sk \"$1\" 2>/dev/null | cut -f1)\n  [ -n \"$kb\" ] || kb=0\n  echo \"$kb\"\n}\n\n# finish <status> writes the result file from MESSAGE and the detail lines the\n# run left in $DETAIL, replacing nothing half-written, and removes the run's\n# scratch files.\nfinish() {\n  message=$(printf '%s' \"$MESSAGE\" | tr '\\n' ' ')\n  {\n    echo \"status=$1\"\n    echo \"message=$message\"\n    [ ! -f \"$DETAIL\" ] || cat \"$DETAIL\"\n  } > \"$DATA/.$REQUEST.tmp\" && mv \"$DATA/.$REQUEST.tmp\" \"$DATA/$REQUEST.result\"\n  rm -rf \"$DETAIL\" \"$WORK\"\n}\n\n# seconds_left prints the seconds of the run's time limit that remain, at\n# least 1: timeout 0 would mean no limit at all.\nseconds_left() {\n  now=$(date +%s)\n  left=$((DEADLINE - now))\n  [ \"$left\" -ge 1 ] || left=1\n  echo \"$left\"\n}\n\n# step_failed <what> <stderr file> <exit status> sets MESSAGE from the step's\n# last line of stderr, or says it ran out of time, and returns 1.\nstep_failed() {\n  line=$(tail -n 1 \"$2\" 2>/dev/null | tr -d '\\r')\n  case \"$3\" in\n    124|143) MESSAGE=\"$1 timed out (the limit is $LIMIT seconds)\" ;;\n    *) if [ -n \"$line\" ]; then MESSAGE=\"$1: $line\"; else MESSAGE=\"$1 failed (exit status $3)\"; fi ;;\n  esac\n  return 1\n}\n\n# --- The runs. Each returns 0 for success, or 1 with MESSAGE saying why. It\n# --- appends \"key=value\" lines to $DETAIL for the result file.\n\n# do_backup streams each volume as a gzipped tar into the destination, at\n# BACKUP_PATH/TS/<volume>.tar.gz. Nothing is staged on disk: the copy's own\n# disk is small. The first failure purges what the run uploaded, so no partial\n# backup is left behind.\ndo_backup() {\n  case \"$TS\" in ''|*[!0-9]*) MESSAGE=\"the request has no timestamp\"; return 1 ;; esac\n  [ -n \"$BACKUP_PATH\" ] || { MESSAGE=\"the request has no backup destination\"; return 1; }\n  found=\n  for dir in \"$ROOT\"/*; do\n    [ -d \"$dir\" ] || continue\n    found=1\n    if ! upload_volume \"$dir\" \"$(basename \"$dir\")\"; then\n      discard_backup\n      return 1\n    fi\n  done\n  [ -n \"$found\" ] || { MESSAGE=\"the service has no volume mounted\"; return 1; }\n  echo \"object=$BACKUP_PATH/$TS/\" >> \"$DETAIL\"\n  apply_retention\n  return 0\n}\n\n# upload_volume <dir> <name> archives one volume and records its sizes.\nupload_volume() {\n  rm -f \"$WORK/tar.status\"\n  {\n    timeout \"$(seconds_left)\" tar -czf - -C \"$1\" --exclude ./.caravana-restore . 2> \"$WORK/tar.err\"\n    echo $? > \"$WORK/tar.status\"\n  } | timeout \"$(seconds_left)\" rclone rcat \"dest:$BACKUP_PATH/$TS/$2.tar.gz\" 2> \"$WORK/rclone.err\"\n  uploaded=$?\n  archived=$(cat \"$WORK/tar.status\" 2>/dev/null)\n  # rclone's word comes first: when it dies, tar fails with a broken pipe.\n  [ \"$uploaded\" -eq 0 ] || { step_failed \"upload of $2\" \"$WORK/rclone.err\" \"$uploaded\"; return 1; }\n  [ -n \"$archived\" ] || archived=1\n  [ \"$archived\" = 0 ] || { step_failed \"archive of $2\" \"$WORK/tar.err\" \"$archived\"; return 1; }\n\n  out=$(timeout \"$(seconds_left)\" rclone size --json \"dest:$BACKUP_PATH/$TS/$2.tar.gz\" 2> \"$WORK/rclone.err\")\n  status=$?\n  [ \"$status\" -eq 0 ] || { step_failed \"size of the archive of $2\" \"$WORK/rclone.err\" \"$status\"; return 1; }\n  bytes=$(printf '%s' \"$out\" | sed -n 's/.*\"bytes\": *\\([0-9][0-9]*\\).*/\\1/p')\n  [ -n \"$bytes\" ] || { MESSAGE=\"the size of the archive of $2 is unreadable: $out\"; return 1; }\n  {\n    echo \"volume.$2.bytes=$bytes\"\n    echo \"volume.$2.size=$(kb_of \"$1\")\"\n  } >> \"$DETAIL\"\n}\n\n# discard_backup removes this run's directory from the destination, as well as\n# it can, and forgets the volumes the run had recorded. It gets its own minute:\n# the run's own time may be spent.\ndiscard_backup() {\n  : > \"$DETAIL\"\n  timeout 60 rclone purge \"dest:$BACKUP_PATH/$TS\" > /dev/null 2>&1\n  return 0\n}\n\n# apply_retention deletes the oldest backups beyond KEEP and lists their\n# timestamps in expired=. The new backup is already safe, so a failure here\n# doesn't fail the run: it is said in the message of a run that succeeded, and\n# what was deleted before the failure is still listed. Only directories named\n# with digits count, so nothing else under BACKUP_PATH is touched, and the new\n# backup is never deleted. No KEEP, or a bad one, deletes nothing.\n#\n# PINNED lists the timestamps of the pinned backups, which are never deleted\n# and don't count against KEEP: KEEP is how many unpinned backups stay. A\n# PINNED that holds anything but digits and spaces can't be trusted, so\n# nothing is deleted and the message says so.\napply_retention() {\n  case \"$KEEP\" in ''|*[!0-9]*|0) return 0 ;; esac\n  if printf '%s' \"$PINNED\" | grep -q '[^0-9 ]'; then\n    MESSAGE=\"the backup is kept, but old backups were not removed: the list of pinned backups is not valid\"\n    return 0\n  fi\n  dirs=$(timeout \"$(seconds_left)\" rclone lsf --dirs-only \"dest:$BACKUP_PATH/\" 2> \"$WORK/rclone.err\")\n  status=$?\n  if [ \"$status\" -ne 0 ]; then\n    step_failed \"listing the old backups\" \"$WORK/rclone.err\" \"$status\"\n    MESSAGE=\"the backup is kept, but old backups were not removed: $MESSAGE\"\n    return 0\n  fi\n  old=$(echo \"$dirs\" | grep -E '^[0-9]+/$' | sort -n)\n  candidates=\n  for d in $old; do\n    d=$(basename \"$d\")\n    is_pinned=\n    for p in $PINNED; do\n      [ \"$d\" != \"$p\" ] || is_pinned=1\n    done\n    [ -n \"$is_pinned\" ] || candidates=\"$candidates $d\"\n  done\n  excess=$(($(echo $candidates | wc -w) - KEEP))\n  [ \"$excess\" -gt 0 ] || return 0\n  expired=\n  for d in $(echo $candidates | tr ' ' '\\n' | head -n \"$excess\"); do\n    [ \"$d\" != \"$TS\" ] || continue\n    timeout \"$(seconds_left)\" rclone purge \"dest:$BACKUP_PATH/$d\" > /dev/null 2> \"$WORK/rclone.err\"\n    status=$?\n    if [ \"$status\" -ne 0 ]; then\n      step_failed \"removing the backup $d\" \"$WORK/rclone.err\" \"$status\"\n      MESSAGE=\"the backup is kept, but old backups were not removed: $MESSAGE\"\n      break\n    fi\n    expired=\"$expired $d\"\n  done\n  [ -z \"$expired\" ] || echo \"expired=$(echo $expired)\" >> \"$DETAIL\"\n}\n\n# do_restore replaces every volume's files with the archives of the backup at\n# OBJECT. It must either restore every volume or leave every volume as it was,\n# so it works in three steps:\n#   1. stage: download each volume's archive into <volume>/.caravana-restore\n#      (on the volume's own disk, where the room for the data already is) and\n#      check that tar can read it. Nothing of the volume is touched yet, so a\n#      missing or damaged archive, even the last one's, changes nothing.\n#   2. swap: volume by volume, move the current files into\n#      .caravana-restore/old (a rename, no copying) and extract the archive.\n#   3. If any extract fails, every volume swapped so far, and that one, is\n#      emptied of what was extracted and gets its old files back.\n# At the end the staging directories are removed, old files with them. The\n# backup path leaves .caravana-restore out of its archives, so nothing of this\n# is ever backed up.\ndo_restore() {\n  [ -n \"$OBJECT\" ] || { MESSAGE=\"the request names no backup to restore\"; return 1; }\n  case \"$OBJECT\" in */) ;; *) OBJECT=\"$OBJECT/\" ;; esac\n  # Old files left by an earlier restore that was cut off or could not put\n  # them back may be the only copy of someone's data: staging again would\n  # delete them, so refuse until a person has looked.\n  for dir in \"$ROOT\"/*; do\n    if [ -d \"$dir/.caravana-restore/old\" ]; then\n      MESSAGE=\"$(basename \"$dir\") has files left in .caravana-restore/old by an earlier restore; check them, then delete that directory\"\n      return 1\n    fi\n  done\n  ROLLBACK_FAILED=\n  found=\n  for dir in \"$ROOT\"/*; do\n    [ -d \"$dir\" ] || continue\n    found=1\n    if ! stage_archive \"$dir\" \"$(basename \"$dir\")\"; then\n      discard_stages\n      return 1\n    fi\n  done\n  [ -n \"$found\" ] || { MESSAGE=\"the service has no volume mounted\"; return 1; }\n\n  SWAPPED=\n  for dir in \"$ROOT\"/*; do\n    [ -d \"$dir\" ] || continue\n    name=$(basename \"$dir\")\n    if ! swap_volume \"$dir\" \"$name\"; then\n      undo_swaps\n      if [ -n \"$ROLLBACK_FAILED\" ]; then\n        MESSAGE=\"$MESSAGE; the old files could not all be put back, they are in the .caravana-restore/old directory of each volume\"\n      else\n        discard_stages\n      fi\n      return 1\n    fi\n    SWAPPED=\"$SWAPPED $name\"\n  done\n  if ! discard_stages; then\n    MESSAGE=\"the volumes are restored, but the old files could not be removed from their .caravana-restore directories\"\n  fi\n  return 0\n}\n\n# stage_archive <dir> <name> downloads the volume's archive and checks it.\nstage_archive() {\n  rm -rf \"$1/.caravana-restore\"\n  mkdir -p \"$1/.caravana-restore\" 2> \"$WORK/mkdir.err\"\n  status=$?\n  [ \"$status\" -eq 0 ] || { step_failed \"preparing $2 for the restore\" \"$WORK/mkdir.err\" \"$status\"; return 1; }\n  timeout \"$(seconds_left)\" rclone copyto \"dest:$OBJECT$2.tar.gz\" \"$1/.caravana-restore/$2.tar.gz\" 2> \"$WORK/rclone.err\"\n  status=$?\n  [ \"$status\" -eq 0 ] || { step_failed \"download of $2\" \"$WORK/rclone.err\" \"$status\"; return 1; }\n  timeout \"$(seconds_left)\" tar -tzf \"$1/.caravana-restore/$2.tar.gz\" > /dev/null 2> \"$WORK/tar.err\"\n  status=$?\n  [ \"$status\" -eq 0 ] || { step_failed \"check of the archive of $2\" \"$WORK/tar.err\" \"$status\"; return 1; }\n}\n\n# swap_volume <dir> <name> moves the volume's files aside and extracts its\n# archive. When it fails it puts this volume back as it was, and says so with\n# ROLLBACK_FAILED if it couldn't.\nswap_volume() {\n  mkdir \"$1/.caravana-restore/old\" 2> \"$WORK/mkdir.err\"\n  status=$?\n  [ \"$status\" -eq 0 ] || { step_failed \"preparing $2 for the restore\" \"$WORK/mkdir.err\" \"$status\"; return 1; }\n  if ! move_entries \"$1\" \"$1/.caravana-restore/old\"; then\n    MESSAGE=\"the files of $2 could not be moved aside\"\n    put_back \"$1\" || ROLLBACK_FAILED=1\n    return 1\n  fi\n  timeout \"$(seconds_left)\" tar -xzf \"$1/.caravana-restore/$2.tar.gz\" -C \"$1\" 2> \"$WORK/tar.err\"\n  status=$?\n  if [ \"$status\" -ne 0 ]; then\n    step_failed \"extract of the archive of $2\" \"$WORK/tar.err\" \"$status\"\n    clear_entries \"$1\"\n    put_back \"$1\" || ROLLBACK_FAILED=1\n    return 1\n  fi\n}\n\n# undo_swaps puts back the volumes that were swapped before a later one failed.\nundo_swaps() {\n  for swapped in $SWAPPED; do\n    clear_entries \"$ROOT/$swapped\"\n    put_back \"$ROOT/$swapped\" || ROLLBACK_FAILED=1\n  done\n}\n\n# put_back <dir> moves a volume's old files back from .caravana-restore/old.\nput_back() {\n  move_entries \"$1/.caravana-restore/old\" \"$1\"\n}\n\n# discard_stages removes every volume's staging directory, the old files in it\n# included. It returns 1 when one could not be removed.\ndiscard_stages() {\n  discarded=0\n  for stage in \"$ROOT\"/*; do\n    [ -d \"$stage\" ] || continue\n    rm -rf \"$stage/.caravana-restore\" || discarded=1\n  done\n  return $discarded\n}\n\n# move_entries <from> <to> moves everything in <from>, hidden files too (a\n# plain * skips them), except a .caravana-restore. It tries every entry and\n# returns 1 if any failed.\nmove_entries() {\n  moved=0\n  for entry in \"$1\"/* \"$1\"/.[!.]* \"$1\"/..?*; do\n    [ -e \"$entry\" ] || [ -L \"$entry\" ] || continue\n    [ \"$(basename \"$entry\")\" != .caravana-restore ] || continue\n    mv \"$entry\" \"$2/\" || moved=1\n  done\n  return $moved\n}\n\n# clear_entries <dir> deletes everything in <dir>, hidden files too, except a\n# .caravana-restore: what a failed extract left behind.\nclear_entries() {\n  for entry in \"$1\"/* \"$1\"/.[!.]* \"$1\"/..?*; do\n    [ -e \"$entry\" ] || [ -L \"$entry\" ] || continue\n    [ \"$(basename \"$entry\")\" != .caravana-restore ] || continue\n    rm -rf \"$entry\"\n  done\n}\n\n# do_restore_sqlite swaps the staged database into place (feature 029,\n# research R5). caravana-sqlite already downloaded and checked the file and\n# staged it at <volume>/.caravana-restore/<request>.db, so the service is\n# stopped only for renames. FILE is the database relative to ROOT,\n# \"<volume>/<path in the volume>\". The steps:\n#   1. read the owner and mode of the current file (of its directory, and 0644,\n#      when there is none) to give them to the staged file;\n#   2. move the file and its -wal, -shm and -journal (a restored database must\n#      not meet the old one's log) into .caravana-restore/old: a rename;\n#   3. give the staged file the owner and mode, and rename it into place;\n#   4. on any failure, move the old files back, and say so if that failed too;\n#   5. remove .caravana-restore, the old files with it.\ndo_restore_sqlite() {\n  # FILE comes from a request file and is the one path this script builds\n  # commands from, so it is checked here too: relative, clean, plain\n  # characters, and a volume followed by a path in it.\n  case \"$FILE\" in\n    ''|/*|*/|*//*|.|..|./*|../*|*/.|*/..|*/./*|*/../*|*[!A-Za-z0-9._@+/-]*)\n      MESSAGE=\"the request names no valid database file\"; return 1 ;;\n  esac\n  case \"$FILE\" in */*) ;; *) MESSAGE=\"the request names no valid database file\"; return 1 ;; esac\n  sqlite_volume=$(echo \"$FILE\" | cut -d/ -f1)\n  dir=\"$ROOT/$sqlite_volume\"\n  db=\"$ROOT/$FILE\"\n  stage=\"$dir/.caravana-restore/$REQUEST.db\"\n  old=\"$dir/.caravana-restore/old\"\n  [ -d \"$dir\" ] || { MESSAGE=\"the volume $sqlite_volume is not mounted\"; return 1; }\n  # Old files left by an earlier restore that was cut off or could not put\n  # them back may be the only copy of someone's data: refuse until a person has\n  # looked.\n  if [ -e \"$old\" ]; then\n    MESSAGE=\"$sqlite_volume has files left in .caravana-restore/old by an earlier restore; check them, then delete that directory\"\n    return 1\n  fi\n  [ -f \"$stage\" ] || { MESSAGE=\"the restored database is not staged at .caravana-restore/$REQUEST.db\"; return 1; }\n\n  parent=$(dirname \"$db\")\n  ancestor=$parent\n  while [ ! -d \"$ancestor\" ]; do ancestor=$(dirname \"$ancestor\"); done\n  if [ -e \"$db\" ]; then\n    owner=$(stat -c %u:%g \"$db\")\n    mode=$(stat -c %a \"$db\")\n  else\n    owner=$(stat -c %u:%g \"$ancestor\")\n    mode=644\n  fi\n  if [ -z \"$owner\" ] || [ -z \"$mode\" ]; then\n    MESSAGE=\"the owner of $FILE could not be read\"\n    rm -rf \"$dir/.caravana-restore\"\n    return 1\n  fi\n  # A directory the file needs and the volume doesn't have (a volume made\n  # again) is made, owned like the nearest directory that exists.\n  if [ ! -d \"$parent\" ]; then\n    mkdir -p \"$parent\" 2> \"$WORK/mkdir.err\"\n    status=$?\n    if [ \"$status\" -ne 0 ]; then\n      step_failed \"preparing the directory of $FILE\" \"$WORK/mkdir.err\" \"$status\"\n      rm -rf \"$dir/.caravana-restore\"\n      return 1\n    fi\n    made=$parent\n    while [ \"$made\" != \"$ancestor\" ]; do\n      chown \"$owner\" \"$made\" 2>/dev/null\n      made=$(dirname \"$made\")\n    done\n  fi\n\n  mkdir \"$old\" 2> \"$WORK/mkdir.err\"\n  status=$?\n  if [ \"$status\" -ne 0 ]; then\n    step_failed \"preparing $sqlite_volume for the restore\" \"$WORK/mkdir.err\" \"$status\"\n    rm -rf \"$dir/.caravana-restore\"\n    return 1\n  fi\n  base=$(basename \"$db\")\n  for suffix in \"\" -wal -shm -journal; do\n    if [ -e \"$db$suffix\" ] || [ -L \"$db$suffix\" ]; then\n      if ! mv \"$db$suffix\" \"$old/$base$suffix\"; then\n        MESSAGE=\"the files of $FILE could not be moved aside\"\n        put_back_sqlite\n        return 1\n      fi\n    fi\n  done\n  if ! chown \"$owner\" \"$stage\" || ! chmod \"$mode\" \"$stage\" || ! mv \"$stage\" \"$db\"; then\n    MESSAGE=\"the restored database could not be put in place at $FILE\"\n    put_back_sqlite\n    return 1\n  fi\n  if ! rm -rf \"$dir/.caravana-restore\"; then\n    MESSAGE=\"the database is restored, but the old files could not be removed from .caravana-restore\"\n  fi\n  return 0\n}\n\n# put_back_sqlite moves the old files back after a failed swap and removes the\n# staging directory. It never deletes the database's own path: when it runs,\n# either that file is still the old one or it was moved aside. When it can't\n# put the files back it says so, and leaves .caravana-restore/old alone: the\n# old files are still there.\nput_back_sqlite() {\n  failed=0\n  for suffix in \"\" -wal -shm -journal; do\n    if [ -e \"$old/$base$suffix\" ] || [ -L \"$old/$base$suffix\" ]; then\n      mv \"$old/$base$suffix\" \"$db$suffix\" || failed=1\n    fi\n  done\n  if [ \"$failed\" -ne 0 ]; then\n    MESSAGE=\"$MESSAGE; the old files could not all be put back, they are in the .caravana-restore/old directory of $sqlite_volume\"\n    return 0\n  fi\n  rm -rf \"$dir/.caravana-restore\"\n}\n\n# --- The request.\n\nhandle_request() {\n  [ -f \"$REQUEST_FILE\" ] || return 0\n  REQUEST= ACTION= OBJECT= NOT_AFTER= LIMIT= KEEP= TS= BACKUP_PATH= FILE= PINNED=\n  set -a\n  . \"$REQUEST_FILE\"\n  [ ! -f \"$DEST_FILE\" ] || . \"$DEST_FILE\"\n  set +a\n  # The ID names a file: letters, digits, \"-\" and \"_\" only.\n  case \"$REQUEST\" in ''|*[!A-Za-z0-9_-]*) return 0 ;; esac\n  case \"$NOT_AFTER\" in ''|*[!0-9]*) return 0 ;; esac\n  [ \"$NOT_AFTER\" -ge \"$(date +%s)\" ] || return 0\n  [ ! -e \"$DATA/$REQUEST.result\" ] || return 0\n\n  # The run's time limit, counted from now. A LIMIT that is no number is\n  # the default of half an hour.\n  case \"$LIMIT\" in ''|*[!0-9]*|0) LIMIT=1800 ;; esac\n  DEADLINE=$(($(date +%s) + LIMIT))\n\n  WORK=\"$DATA/.$REQUEST.work\"\n  DETAIL=\"$DATA/.$REQUEST.detail\"\n  mkdir -p \"$WORK\" || return 0\n  rm -f \"$DETAIL\"\n  MESSAGE=\n  case \"$ACTION\" in\n    backup) if do_backup; then finish succeeded; else finish failed; fi ;;\n    restore) if do_restore; then finish succeeded; else finish failed; fi ;;\n    restore-sqlite) if do_restore_sqlite; then finish succeeded; else finish failed; fi ;;\n    *) MESSAGE=\"unknown action\"; finish failed ;;\n  esac\n}\n\nmeasure_sizes\n( handle_request )\nexit 0\n"]
        entrypoint = ["/bin/sh", "-c"]
        image = "rclone/rclone@sha256:3103526c506266a9ecdf064efe99bf3677d92ef6407af124d8c56b4f49cbaa51"
      }
      resources {
        cpu = 50
        memory = 32
        memory_max = 512
      }
      volume_mount {
        volume = "data"
        destination = "/caravana-volumes/data"
        read_only = false
      }
      template {
        data = "{{ with nomadVar \"nomad/jobs/shop/db/caravana-volumes\" }}{{ range .Tuples }}{{ if not (.K | regexMatch \"^RCLONE_CONFIG_DEST_\") }}{{ .K }}='{{ .V | replaceAll \"'\" \"'\\\\''\" }}'\n{{ end }}{{ end }}{{ end }}"
        destination = "local/request.env"
        env = false
        change_mode = "noop"
      }
      template {
        data = "{{ with nomadVar \"nomad/jobs/shop/db/caravana-volumes\" }}{{ range .Tuples }}{{ if .K | regexMatch \"^RCLONE_CONFIG_DEST_\" }}{{ .K }}='{{ .V | replaceAll \"'\" \"'\\\\''\" }}'\n{{ end }}{{ end }}{{ end }}"
        destination = "secrets/destination.env"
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
        command = "/bin/sh"
        image = "busybox@sha256:bdf57e528e45e4433820e045b29b4597825a1c9e38353532d90a01445013f82e"
      }
      resources {
        cpu = 20
        memory = 16
      }
      template {
        data = "{{ range nomadService \"shop-web-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} web\n{{ end }}{{ end }}{{ range nomadService \"shop-api-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} api\n{{ end }}{{ end }}{{ range nomadService \"shop-db-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} db\n{{ end }}{{ end }}{{ range nomadService \"shop-turn-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} turn\n{{ end }}{{ end }}{{ range nomadService \"shop-legacy-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} legacy\n{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ $k := printf \"n:%s\" $n }}{{ if scratch.Key $k }}{{ scratch.Set $k \"\" }}{{ else }}{{ scratch.Set $k $svc }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ if and (eq (scratch.Get (printf \"n:%s\" $n)) $svc) (ne $n \"web\") (ne $n \"api\") (ne $n \"db\") (ne $n \"turn\") (ne $n \"legacy\") }}{{ range nomadService $svc }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} {{ $n }}\n{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}"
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
  group "turn" {
    count = 1
    shutdown_delay = "5s"
    meta = {
      "caravana.deployment" = "d1"
      "caravana.spec" = "c58f9217093a4f46"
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
        to = 8081
      }
      port "turn" {
        static = 3478
        to = 3478
        host_network = "public"
      }
    }
    service {
      name = "shop-turn"
      port = "http"
      provider = "nomad"
      check {
        name = "health"
        type = "http"
        path = "/up"
        interval = "10s"
        timeout = "2s"
      }
    }
    service {
      name = "shop-turn-internal"
      port = "http"
      provider = "nomad"
      address_mode = "alloc"
      tags = ["caravana-place=default/production", "caravana-name=shop-turn"]
      canary_tags = ["caravana-place=default/production", "caravana-name=shop-turn", "caravana.canary=true"]
    }
    task "turn" {
      driver = "docker"
      config {
        image = "ghcr.io/acme/turn@sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"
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
        command = "/bin/sh"
        image = "busybox@sha256:bdf57e528e45e4433820e045b29b4597825a1c9e38353532d90a01445013f82e"
      }
      resources {
        cpu = 20
        memory = 16
      }
      template {
        data = "{{ range nomadService \"shop-web-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} web\n{{ end }}{{ end }}{{ range nomadService \"shop-api-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} api\n{{ end }}{{ end }}{{ range nomadService \"shop-db-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} db\n{{ end }}{{ end }}{{ range nomadService \"shop-turn-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} turn\n{{ end }}{{ end }}{{ range nomadService \"shop-legacy-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} legacy\n{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ $k := printf \"n:%s\" $n }}{{ if scratch.Key $k }}{{ scratch.Set $k \"\" }}{{ else }}{{ scratch.Set $k $svc }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ if and (eq (scratch.Get (printf \"n:%s\" $n)) $svc) (ne $n \"web\") (ne $n \"api\") (ne $n \"db\") (ne $n \"turn\") (ne $n \"legacy\") }}{{ range nomadService $svc }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} {{ $n }}\n{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}"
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
  group "worker" {
    count = 1
    shutdown_delay = "5s"
    meta = {
      "caravana.deployment" = "d1"
      "caravana.spec" = "47e101982f6ac8d5"
    }
    update {
      canary = 1
    }
    disconnect {
      lost_after = "1h0m0s"
      replace = true
      reconcile = "keep_original"
    }
    network {
      mode = "bridge"
    }
    task "worker" {
      driver = "docker"
      config {
        image = "ghcr.io/acme/worker@sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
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
        command = "/bin/sh"
        image = "busybox@sha256:bdf57e528e45e4433820e045b29b4597825a1c9e38353532d90a01445013f82e"
      }
      resources {
        cpu = 20
        memory = 16
      }
      template {
        data = "{{ range nomadService \"shop-web-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} web\n{{ end }}{{ end }}{{ range nomadService \"shop-api-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} api\n{{ end }}{{ end }}{{ range nomadService \"shop-db-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} db\n{{ end }}{{ end }}{{ range nomadService \"shop-turn-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} turn\n{{ end }}{{ end }}{{ range nomadService \"shop-legacy-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} legacy\n{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ $k := printf \"n:%s\" $n }}{{ if scratch.Key $k }}{{ scratch.Set $k \"\" }}{{ else }}{{ scratch.Set $k $svc }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ if and (eq (scratch.Get (printf \"n:%s\" $n)) $svc) (ne $n \"web\") (ne $n \"api\") (ne $n \"db\") (ne $n \"turn\") (ne $n \"legacy\") }}{{ range nomadService $svc }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} {{ $n }}\n{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}"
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
  group "legacy" {
    count = 1
    shutdown_delay = "5s"
    meta = {
      "caravana.deployment" = "d1"
      "caravana.spec" = "5a416cd68d2bab19"
    }
    update {
      canary = 1
    }
    network {
      mode = "bridge"
      port "http" {
        to = 9000
      }
    }
    service {
      name = "shop-legacy"
      port = "http"
      provider = "nomad"
      tags = ["traefik.enable=true", "traefik.http.routers.shop-legacy.rule=Host(`legacy.example.com`)", "traefik.http.routers.shop-legacy.entrypoints=websecure", "traefik.http.routers.shop-legacy.tls=true", "traefik.http.routers.shop-legacy.middlewares=shop-legacy-retry", "traefik.http.middlewares.shop-legacy-retry.retry.attempts=3"]
      canary_tags = ["caravana.canary=true"]
      check {
        name = "health"
        type = "tcp"
        interval = "10s"
        timeout = "2s"
      }
    }
    service {
      name = "shop-legacy-internal"
      port = "http"
      provider = "nomad"
      address_mode = "alloc"
      tags = ["caravana-place=default/production", "caravana-name=shop-legacy"]
      canary_tags = ["caravana-place=default/production", "caravana-name=shop-legacy", "caravana.canary=true"]
    }
    task "legacy" {
      driver = "docker"
      config {
        image = "ghcr.io/acme/legacy@sha256:ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff"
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
        command = "/bin/sh"
        image = "busybox@sha256:bdf57e528e45e4433820e045b29b4597825a1c9e38353532d90a01445013f82e"
      }
      resources {
        cpu = 20
        memory = 16
      }
      template {
        data = "{{ range nomadService \"shop-web-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} web\n{{ end }}{{ end }}{{ range nomadService \"shop-api-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} api\n{{ end }}{{ end }}{{ range nomadService \"shop-db-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} db\n{{ end }}{{ end }}{{ range nomadService \"shop-turn-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} turn\n{{ end }}{{ end }}{{ range nomadService \"shop-legacy-internal\" }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} legacy\n{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ $k := printf \"n:%s\" $n }}{{ if scratch.Key $k }}{{ scratch.Set $k \"\" }}{{ else }}{{ scratch.Set $k $svc }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ range nomadServices }}{{ if .Tags | contains \"caravana-place=default/production\" }}{{ $svc := .Name }}{{ range .Tags }}{{ if regexMatch \"^caravana-name=\" . }}{{ $n := regexReplaceAll \"^caravana-name=\" \"\" . }}{{ if and (eq (scratch.Get (printf \"n:%s\" $n)) $svc) (ne $n \"web\") (ne $n \"api\") (ne $n \"db\") (ne $n \"turn\") (ne $n \"legacy\") }}{{ range nomadService $svc }}{{ if not (.Tags | contains \"caravana.canary=true\") }}{{ .Address }} {{ $n }}\n{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}{{ end }}"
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
