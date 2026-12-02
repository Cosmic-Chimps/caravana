# Files in a copy (branch `alta/zippy-canon-r3qb`)

Files in a copy (CodeAlta task `2g4z`, worktree branch `alta/zippy-canon-r3qb`): browse and download the files Nomad keeps for a
running copy. No spec folder, no migration, no module, no policy change (`read-fs` since 016). API 0.69.0.
- Lab facts (2026-11-28): Nomad's allocation directory is `alloc/` (`data`, `logs`, `tmp`) and one folder per task (`local`, `tmp`,
  `secrets`, `private`); with docker the container's own root and its volumes aren't in it. `ls`/`stat` of a task's `secrets` or
  `private` answer 500 "Reading secret file prohibited", `readat` the same text in a 200. **Nomad follows a relative symlink and checks
  `secrets` only against the path as written**: an app's `local/peek -> ../secrets/x` was served; an absolute link or one that climbs
  out is "path escapes the alloc directory".
- `internal/deploy/files.go`: `CleanFilePath` (no `.`/`..`/empty parts, NUL, backslash; a task's `secrets`/`private` is
  `ErrPathNotAllowed`), `ListFiles`, `StatFile`, `ReadFile` (1 MiB `readat` chunks, each length checked, never quoting a body).
  `entryAt` walks a path by listing each folder from the root and follows no link (`ErrPathIsLink`); only a regular file is read
  (`FileInfo.Kind`: `file`, `folder`, `link`, `other`; logmon's pipes are `ErrSpecialFile`). `deploytest` serves a general tree with
  `WriteAllocFile`/`WriteAllocLink`, following links and refusing secrets as the lab's Nomad does.
- `service/copyfiles.go`: the checks of Run a command (the app's running copy, not stopped), `ListCopyFiles`, `StatCopyPath`,
  `CopyFileText` (512 KiB, UTF-8 without NUL), `OpenCopyFile` + `WriteTo`; a view and a download are the audit action `read a file`
  (copy, path, `as`), a listing isn't; the API's download and the console's two file routes are GETs that open an audit
  scope without a fallback (`auditedReads` in `api/audit.go` and `ui/audit.go`), so the entry has its door and address. API `listCopyFiles` and `downloadCopyFile` (`internal/httpx.Download`: headers with the first
  byte, attachment, `nosniff`, `no-store`), code `file_not_found`, path refusals 422 on `path`; maintain role, deploy tokens denied.
- Console: `/apps/{id}/copies/{copyId}/files?path=` and `/files/download`, a Files link beside Terminal, no script; a refusal that
  knows the app and copy is drawn in the page with the copy's root (422/404/409/502), and the files and terminal pages name the app by
  its place label (`appHeading`). Every app page's tab title comes from `appShell` (task fg69): "web (Shop › staging) · Deployments",
  never the ID (`appPageTitle`; `TestAppPagesTitleTheAppByName` walks every app route). `CleanFilePath` refuses `secrets`/`private` as the second part under any first part (a service may be
  named `alloc`). Gate step
  `copy-files` (`gate_files_test.go`: listings, downloads, the app's links into `secrets` listed as links and refused, the audit,
  no sentinel anywhere).
