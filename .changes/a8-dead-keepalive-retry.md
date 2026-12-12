---
bump: patch
---
fix(proxy): replay a request once when a pooled keep-alive socket was already reaped

An idle keep-alive socket the upstream edge closed (load-balancer idle
timeout, NAT mapping reaped) made the next request fail even though nothing
reached the provider. send now detects that shape (stdlib idle-close wording,
io.EOF, ECONNRESET or EPIPE anywhere in the error chain) and replays the
request exactly once on a fresh socket, after dropping the rest of the idle
set. Only a request whose body can be rebuilt (req.GetBody) is replayed; a
replay that still fails is reported once.
