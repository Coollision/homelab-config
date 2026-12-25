# TODO: let Claude log in to websites with Vaultwarden credentials {#claude-browser-login}

[← Back to Home](../Home.md) · Related: [Claude agent gateway and remote sessions](claude-agent-gateway.md) · [Recurring checks](recurring-checks.md#agent-access-phone-approval)

> **Status (2026-12-26): waiting, nothing built.** Parked until Bitwarden Agent Access can approve a request from the
> phone ([bitwarden/agent-access#166](https://github.com/bitwarden/agent-access/issues/166)). Today approval needs a
> terminal on a computer that is switched on. The login-less browser for public pages does work already
> (`tests/claude/playwright-mcp`, `tests` branch).

## Goal {#goal}

The owner says "log in to X". If Vaultwarden has a login for X and the owner approves, Claude gets a logged-in browser
without seeing the password. Any site with a saved login, no fixed list, and the address must match the Vaultwarden item.

## Preferred design {#design}

[Bitwarden Agent Access](https://github.com/bitwarden/agent-access) (`aac`): the vault is unlocked on the owner's own
device, and a remote side gets one login per approved request over an end-to-end encrypted tunnel.

1. A temporary login pod asks for the login of one domain.
2. The owner approves on their own device. Only that login is released.
3. The pod checks the address, fills in the form and submits it in one step, then hands the browser to Claude.
4. Browser and cookies are gone when the task ends.

**Address check**, done by the login pod and never by the model:

- `https` and exactly the same host as in the item. A wider match only when the owner sets it on that item.
- Checked right before filling, again after redirects; the field must be in the top frame and the form must post to the same site.
- No address in the item: no login. Several items for one host: the owner picks.

## Limits to accept {#limits}

- Sessions are cluster-admin, so a misled session can still intercept the one approved login. The rest of the vault and
  the master password stay out of the cluster.
- Nothing stops a misled session from acting on a site it is logged in to.
- Captchas, passkeys and 2FA by SMS or app need the owner.
- Leave out: bank, email, government, and Google, Microsoft or Apple accounts.

## Decided against {#decided-against}

| Idea | Why not |
|---|---|
| Master password or full-vault API key in the cluster | One `kubectl exec` away from every session |
| Approval through Home Assistant | Sessions hold a Home Assistant token and can fake the answer |
| Cookies in Vault `kv/` | Every session can read them, and a cookie is almost as good as the password |
| Playwright's `--secrets` option | Does not check the site: the model could type the secret into any page |

Usable today without building anything: Claude in Chrome with the Bitwarden extension, in a separate browser profile on
the owner's computer.

## When phone approval exists {#next-steps}

- [ ] Check that `aac` works with Vaultwarden (not tested yet) and that every request needs its own approval.
- [ ] Check the relay: the bundled one is meant for demo and development. Can it be self-hosted?
- [ ] Trial with one test account on an unimportant site.
- [ ] Only then plan the login pod, with an independent review before anything is deployed.
