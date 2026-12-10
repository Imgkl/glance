# Local Tailscale exit-node switch

This fork can add an exit-node switch to a widget that lists your own Tailscale node. It is opt-in, and only controls the Tailscale container named by the administrator. It does not change the default route on any client, approve routes, or change subnet advertisements.

```yaml
server:
  tailscale-exit-node:
    container: tailscale
    origin: http://dashboard.example.test:1011
    api-key: ${TAILSCALE_API_KEY} # optional; only used to read route approval
```

Set `origin` to the exact origin of your dashboard (no path or trailing slash), and mount the Docker Unix socket at `/var/run/docker.sock` if your Glance setup already trusts Docker administration. For a compact one-line roster, include [the example widget](examples/tailscale-devices.yml) and set `options.exit-node-name` to your local node's display name. The compact control uses `<tailscale-exit-node data-device="pi5"></tailscale-exit-node>` above the list. The name only labels the control; `server.tailscale-exit-node.container` still determines which container it operates. A plain `<tailscale-exit-node>` can still be used inline. Give each device row a stable `data-key` (e.g. the device ID) for widget refreshes.

Only enable this on a dashboard whose users are trusted to change the local node's exit-node setting. Glance requires any configured Glance login, rejects writes from any other browser origin, and accepts only an on/off boolean. If you do not configure a Glance login, anyone who can access the configured Glance address can operate it. The Docker socket grants substantial host privileges even when mounted `:ro`; this feature does not require a second socket mount or a new Tailscale write credential.

For the official Tailscale image with an already provisioned persistent state volume, make sure startup preserves CLI preference changes. In containerboot v1.104.4, `TS_AUTH_ONCE=true` uses `tailscale set` for an already authenticated node, so `TS_ROUTES` can stay configured and the last exit-node setting survives. The default startup that runs `tailscale up` with other flags may reject a previously enabled exit-node setting because the flag is absent. Test your boot configuration before enabling the switch. If your original node used `TS_ACCEPT_DNS=true`, preserve that explicitly. Do not replace the state volume or re-register the node to apply this setting.

**Awaiting approval** means that Tailscale sees the advertised default routes but hasn't enabled them. Approve the device under **Machines → Edit route settings → Use as exit node** in the Tailscale admin console, or use existing tailnet auto-approval. **Available** means approved in Tailscale, not that any client is using it. **Approval unknown** means the local setting is on but the approval API couldn't be read. A client still has to select the exit node.

Turning the switch off stops advertising exit routes. Clients using the node may lose connectivity until they deselect it or switch to another one. Roll back the Glance integration by removing `server.tailscale-exit-node` and the template element. This does not change the node's last setting.
