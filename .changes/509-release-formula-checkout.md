## Fixed

- `.github/workflows/release.yml`: the manifest publish step checks out `origin/main` with `git checkout -f -B publish-manifest FETCH_HEAD`. The tag checkout's `Formula/routerx.rb` is regenerated from this build's `SHA256SUMS.txt` before that checkout and differed from `main`'s, so a plain checkout aborted with "Your local changes to the following files would be overwritten by checkout: Formula/routerx.rb" and failed the release. Both files are rewritten from `/tmp` right after the checkout, so discarding them is intended.

## Verification

- `python -c "import yaml; yaml.safe_load(open('.github/workflows/release.yml'))"` -> parses.
- `actionlint` is not installed in this environment, so the workflow was not linted; the change is one documented git flag.
