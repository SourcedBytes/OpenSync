# openroute website

A static, single-page site built with Vite. No framework.

```sh
cd site
npm install
npm run dev       # http://localhost:5173/OpenSync/
npm run build     # writes dist/
```

`.github/workflows/site.yml` builds it and deploys it to GitHub Pages on every
push to `main` that touches `site/`. Turn Pages on once under the repository's
Settings, Pages, Source: GitHub Actions.

The page is served under `/<repository name>/`. For a custom domain, build with
`BASE=/` and add `public/CNAME`.

Download links point at `releases/latest/download/<asset>`, so they follow each
new release with no change here, as long as asset names stay the same.
Only state facts the README backs; there are no user counts or testimonials.
