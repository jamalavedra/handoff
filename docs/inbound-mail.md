# Mail to Handoff

People forward a mail to their secret address (Settings → Apps) and it becomes a task. Handoff doesn't run a mail server: something that receives mail for your domain posts each raw message to it.

1. Pick a domain or subdomain only for this, e.g. `in.example.com`, and point its MX records at your provider.
2. Set `HANDOFF_MAIL_DOMAIN=in.example.com` and `HANDOFF_MAIL_SECRET` (32 or more random characters, or your Mailgun signing key), and restart.
3. Have the provider send every address at that domain to `POST <HANDOFF_BASE_URL>/api/mail/inbound`.

A mail is accepted when it's addressed to someone's current address, comes from that person's own email or a sender they trust, and wasn't marked `dmarc=fail` in the first `Authentication-Results` header. The answer is `200` when it was stored (or already had been), `406` when it never will be, and anything else means send it again.

## Any provider that can run a script

The body is the raw message (RFC 5322). Sign it as Handoff signs its own webhooks:

```
X-Handoff-Signature: t=<unix seconds>,v1=<hex HMAC-SHA256 of "<t>.<body>" with the secret>
```

If the envelope recipient isn't in the message's headers (a mail forwarded automatically, or a Bcc), add it as a `Delivered-To` header on top. For example, a Cloudflare Email Worker, with `HANDOFF_URL` and `MAIL_SECRET` as its variables:

```js
export default {
  async email(message, env) {
    const enc = new TextEncoder();
    const raw = new Uint8Array(await new Response(message.raw).arrayBuffer());
    const body = new Blob([`Delivered-To: ${message.to}\r\n`, raw]);
    const t = Math.floor(Date.now() / 1000);
    const key = await crypto.subtle.importKey("raw", enc.encode(env.MAIL_SECRET), { name: "HMAC", hash: "SHA-256" }, false, ["sign"]);
    const mac = await crypto.subtle.sign("HMAC", key, await new Blob([`${t}.`, body]).arrayBuffer());
    const v1 = [...new Uint8Array(mac)].map((b) => b.toString(16).padStart(2, "0")).join("");
    const res = await fetch(`${env.HANDOFF_URL}/api/mail/inbound`, {
      method: "POST",
      headers: { "Content-Type": "message/rfc822", "X-Handoff-Signature": `t=${t},v1=${v1}` },
      body,
    });
    if (res.status === 406) message.setReject("Not accepted");
    else if (!res.ok) throw new Error(`Handoff answered ${res.status}`);
  },
};
```

## Mailgun

Add a route that forwards to `<HANDOFF_BASE_URL>/api/mail/inbound?as=mime`: a URL that ends in `mime` makes Mailgun post the raw message. `HANDOFF_MAIL_SECRET` is the account's HTTP webhook signing key. Its signature covers the time and a token, not the message itself, so use an `https` address.
