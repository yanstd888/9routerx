fix(media): close the dial response body when the Gemini Live dial fails

`liveSTTSession.run` discarded the `*http.Response` that gorilla/websocket
returns on a failed `DialContext`. On a non-101 handshake that response still
owns an open connection, so every failed dial attempt (reconnect loop on a
flaky upstream) leaked one connection until GC. Keep the response and close
its body before returning the 502.
