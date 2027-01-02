## Changed

- The credential-vault-off banner now shows how many credentials are currently stored plaintext and states that the warning cannot be dismissed while encryption is off, so the exposure is quantified instead of generic.

## Verification

- `bun test src/components/credentialVaultBanner.test.ts` — banner contract test pins the plaintext count and the non-dismissible wording; rendering still does not gate on sealed-credential counts.
