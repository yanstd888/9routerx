## Added

- FreeMilk (`fm/`) lists six candidate chat models. The executor uses the signed-in account's catalog to select a mode, reports exhausted daily allowance and retries once after a successful 401 refresh.
- Access is off by default. Set `FREEMILK_ENABLED=true` and restart the gateway. In FreeMilk, choose **Login dengan Google**, sign in in the new tab, paste the full redirect URL and choose **Selesaikan login**.
- Adapted from caigee-cmd/cli2api at `bdbb1a0b` (MIT) and keicodex/freemilk-bridge at `5b62c76` (MIT, pool architecture reference). The client sends the reference client's public identity headers; the iOS attestation path is not used.

## Verification

- Local HTTP fixtures cover PKCE, SQLite storage, model selection, SSE, refresh and quota classification. Live sign-in and end-to-end chat remain owner-gated and unverified.
