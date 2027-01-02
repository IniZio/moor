# Hosts

A host is a machine that runs your tasks. You manage hosts on the Hosts page.

## Add

Press Add host. The dialog shows a line to paste. Paste it in a shell on the host. The join installs a systemd user service named `moor-runner-<id>.service` and starts it. The row turns Online when the host links.

Pasting the line again on a host that is already added updates it in place.

## Monitor

Each row shows a state.

- Online. The host is linked and takes tasks. The row shows how many are running.
- Updating. The host is moving to a new build. Its tasks keep running.
- Draining. The host finishes its tasks and takes no new ones.
- Offline. The portal has not heard from the host. The row shows when it last did.
- Joining. The host was added but has not linked yet.
- Revoked. The host was cut off and cannot link again.

To read the log of a runner, run on the host:

```
journalctl --user -u moor-runner-<id> -n 50
```

## Troubleshoot

An Offline row shows the two commands to run on the host. The first reads the log. The second restarts the runner:

```
systemctl --user restart moor-runner-<id>
```

The row also shows the host check. Each line says what the host has or lacks, with the fix. Read the lines marked "no" first.

- Linger is off. The runner stops when you log out. Run `loginctl enable-linger`.
- No systemd user manager. The host is allowed, but the runner runs in the shell you pasted the line into. It stops when the shell closes and does not update itself. The row warns about it.
- Boxes have no shared processor cap. The runner puts every Box in the `moor-boxes.slice` systemd slice. One quota on that slice caps all Boxes together at the host's processors minus 4. That leaves 4 for the host. The runner has no root to set the quota. Run this once on the host, here for 12 processors. `sudo systemctl set-property moor-boxes.slice CPUQuota=800%`. It persists across reboots. A host whose Docker does not use the systemd cgroup driver skips this line.
- Another runner already drives the same Docker. Remove that host on the Hosts page, then join again.

## Update

The runner updates itself when the portal offers a signed build. A release that changed nothing in the runner offers none, so a host may show an older build than the portal. It links the new build, and if that build does not link within 2 minutes it goes back to the old one. The row shows the update state under the host.

A runner in a shell does not update. The row says so. Stop the runner and paste the Add host line again.

## Remove

Open the row menu and press Revoke. Its running tasks fail and the host cannot link again. Then stop the service on the host:

```
systemctl --user disable --now moor-runner-<id>
```
