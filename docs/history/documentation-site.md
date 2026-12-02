# The documentation site (branch `docs-site`)

The documentation site (branch `docs-site`, 2026-11-26): the user guide is the Markdown under `docs/` (new
pages in `docs/guide/`, the per-feature docs in `docs/*.md`), published to GitHub Pages
(`https://cosmic-chimps.github.io/caravana/`) by `.github/workflows/pages.yml` from the Astro Starlight
site in `site/`. `site/pages.mjs` maps each page to its source and `site/sidebar.mjs` places it;
`site/scripts/collect.mjs` writes the pages at build time and fails on a dead link, a page outside the
sidebar, frontmatter in a source or an image outside `docs/images/`. Sources have no frontmatter, start
with one `# ` title, link to each other with relative paths and show a screenshot as a `<picture>` (dark
`<source>`, light `<img>`), which the site turns into two images that follow its own theme. The
screenshots are made by `site/scripts/screenshots/run.sh`, never by hand: it starts `TestDocsDemo`
(`internal/ui/docsdemo*_test.go`, a console over the fake Nomad with a made-up installation: project
`shop`, `ana@example.com`, `caravana.example.com`; skipped unless `CARAVANA_DOCS_DEMO` is set), walks
it with Playwright in both themes and writes `docs/images/<name>-{light,dark}.png`. `site/README.md` is
the site's manual, and the look is the designer's ruling. **A feature that changes what a user sees or
does updates its page (and its screenshot) in the same branch.**
