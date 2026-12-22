# Reverse proxy deployment (HTTPS / exposing only 443)

This page shows how to put ARTEX behind an HTTPS reverse proxy such as nginx: the proxy settings
the live activity stream needs, and how to keep the login rate limit and HSTS working behind it.
For quick remote access without a proxy, an SSH tunnel is simpler; see
[Accessing the console from another machine](../getting-started/install.md#accessing-the-console-from-another-machine).

The frontend, API and SSE stream share port 8787 (the binary listens on `127.0.0.1:8787` by
default; the Docker container publishes on `127.0.0.1`), and the activity stream is same-origin by
default, so **no `NEXT_PUBLIC_SSE_BASE` is needed**: expose 443 and keep 8787 internal.

## nginx configuration

SSE keeps a long-lived connection with continuous pushes, so the proxy **must disable buffering**;
otherwise the browser connects but never receives events.

Redirect plain HTTP first, so a bookmarked `http://` URL never reaches the app unencrypted:

```nginx
server {
    listen 80;
    server_name your.domain.com;
    return 301 https://$host$request_uri;
}
```

Then the TLS server:

```nginx
server {
    listen 443 ssl;
    server_name your.domain.com;
    # ssl_certificate / ssl_certificate_key ...

    location / {
        # 512 MiB combined file limit plus 1 MiB of multipart metadata.
        client_max_body_size 513m;
        proxy_request_buffering off;

        proxy_pass http://127.0.0.1:8787;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;

        # SSE essentials: buffering off, long timeouts, HTTP/1.1
        proxy_buffering off;
        proxy_cache off;
        proxy_read_timeout 3600s;
        proxy_http_version 1.1;
        proxy_set_header Connection "";
    }
}
```

## Login rate limit behind a proxy

Login allows 10 attempts per minute per client IP. Behind a
proxy every request comes from the proxy's address, so without further setup all users share one
budget and an attacker who fails 10 logins blocks everyone, admin included, for up to 15 minutes.
Keep the `X-Forwarded-For` line and set `ARTEX_TRUSTED_PROXIES` (comma-separated CIDRs, empty by
default) to the address ARTEX sees the proxy connect from:

- **nginx and ARTEX both on the host** (binary, `./start.sh` from a release archive or `scripts/start.sh` in a checkout): the peer is `127.0.0.1`; start ARTEX
  with `ARTEX_TRUSTED_PROXIES=127.0.0.1/32`.
- **nginx on the host, ARTEX in Docker** (`docker-compose.yml`): the connection reaches the
  container from the Docker bridge gateway (a `172.x` address), not from `127.0.0.1`. Find it with
  `docker network inspect artex-claude-bughunter-kai_default --format '{{(index .IPAM.Config 0).Gateway}}'`
  (the network is `<project directory>_default`, so adjust the name if your checkout directory
  differs), put `ARTEX_TRUSTED_PROXIES=<gateway>/32` in `.env`, then `docker compose up -d`.

For a peer in that list, ARTEX reads `X-Forwarded-For` from the right and takes the first address
that is not a trusted proxy; from any other peer the header is ignored. Trust only proxies you run:
a trusted peer can claim any client address.

## Security headers

Every response carries `X-Content-Type-Options: nosniff`, a same-origin
referrer policy and a `frame-ancestors 'self'` CSP; console documents additionally get a
`Permissions-Policy` and COOP/CORP. `Strict-Transport-Security` is sent only when the request is
known to be HTTPS: directly over TLS, or via `X-Forwarded-Proto: https` from a trusted proxy. The
same list above enables it, so with nginx in front, the 443 server answers with HSTS after you set
`ARTEX_TRUSTED_PROXIES`.

### Embedding the console

`ARTEX_FRAME_ANCESTORS` takes a comma-separated list of HTTPS parent origins (for example
`https://console.example.com`) that may show the console in an iframe. The CSP `frame-ancestors`
then carries those origins and `X-Frame-Options` is omitted; the rest of the policy is unchanged.
Empty (the default) keeps `frame-ancestors 'self'` and `X-Frame-Options: SAMEORIGIN`. Only list
origins you control: a page on one of them can frame the console with the signed-in operator's
session.

In this fork the session cookie is `SameSite=Strict`, so the embedded console is signed in only
when the parent page is on the same site as the console (`console.example.com` framing
`artex.example.com`). A parent on another site shows the login page and cannot sign in.

## Session cookie

The console's session is an `HttpOnly`, `SameSite=Strict` cookie set at login. Over HTTPS (the
same rule as HSTS) it is `Secure` and named `__Host-artex_session`; over plain HTTP it is
`artex_session`. Behind a TLS proxy, set `ARTEX_TRUSTED_PROXIES` so the server knows the
request is HTTPS; otherwise the cookie is set without `Secure`. The proxy must pass `Cookie` and
`Set-Cookie` through unchanged and must not strip the `X-ARTEX-CSRF` request header, which the
console sends on every API call. Changing the scheme (moving from HTTP to HTTPS) signs every
browser out once, because the cookie name changes.

## A separate origin for SSE

Only when SSE needs a different origin from the page (e.g. a dedicated subdomain) should you set
`NEXT_PUBLIC_SSE_BASE` **at build time** (it is baked into the static bundle during `next build`;
setting it at container runtime has no effect). The streams authenticate with the session cookie,
which the browser sends to the console's own origin only, so a stream on another origin is
refused with 401 unless that origin is the same as the console's.

> [!WARNING]
> The one-time setup token only guards the first account claim. Do not expose the console to the
> internet before `/setup` is completed, and keep the proxy behind a firewall or additional
> authentication where possible.
