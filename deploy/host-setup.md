# Host setup (any Linux VM, Debian 12 or Ubuntu 24.04)

Provider-neutral. Do this once on a fresh VM, as root over the provider's console or first SSH login. Nothing here is automated on purpose: read each step.

## 1. Deploy user, SSH keys only

```
adduser --disabled-password --gecos "" deploy
install -d -m 700 -o deploy -g deploy /home/deploy/.ssh
# paste your public key:
nano /home/deploy/.ssh/authorized_keys
chown deploy:deploy /home/deploy/.ssh/authorized_keys
chmod 600 /home/deploy/.ssh/authorized_keys
usermod -aG sudo deploy      # only if you want sudo for admin work; see note below
passwd deploy                # needed for sudo: the account is made without a password, and sudo asks for it
```

SSH still accepts keys only (below); the password is used for `sudo` only.

Create `/etc/ssh/sshd_config.d/10-hardening.conf`:

```
PasswordAuthentication no
KbdInteractiveAuthentication no
PermitRootLogin no
PubkeyAuthentication yes
AllowUsers deploy
```

Open a second terminal and confirm `ssh deploy@<host>` works with your key BEFORE closing the root session, then `systemctl reload ssh`.

Note: membership of the `docker` group (step 4) is root-equivalent. Keep the user's key protected and do not add other users.

## 2. Firewall: 22, 80, 443 only

```
apt-get install -y ufw
ufw default deny incoming
ufw default allow outgoing
ufw allow 22/tcp
ufw allow 80/tcp
ufw allow 443/tcp
ufw allow 443/udp     # HTTP/3
ufw enable
```

Caddy uses HTTP/3 (UDP 443) and logs "failed to sufficiently increase receive buffer size" unless the kernel allows bigger UDP buffers. Set them once:

```
printf 'net.core.rmem_max=7500000\nnet.core.wmem_max=7500000\n' > /etc/sysctl.d/99-gdm-udp-buffers.conf
sysctl --system
```

Docker publishes ports by editing iptables directly and can bypass ufw. That is fine here because only Caddy publishes ports (80, 443) and the compose file publishes nothing else. Still run `bash deploy/verify.sh <https-url>` from another machine: it checks that 5432 and 8080 are closed. If your provider has a cloud firewall, mirror the same three rules there.

## 3. Unattended security upgrades

```
apt-get update && apt-get install -y unattended-upgrades
dpkg-reconfigure -plow unattended-upgrades    # answer Yes
```

Optionally set `Unattended-Upgrade::Automatic-Reboot "true";` and `Automatic-Reboot-Time "04:00";` in `/etc/apt/apt.conf.d/50unattended-upgrades` (the containers have `restart: unless-stopped` and come back by themselves).

## 4. Docker from the official repository

Follow the current instructions for your distribution at https://docs.docker.com/engine/install/ (add Docker's apt repository and its GPG key, then install `docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin`). Do not use the distribution's `docker.io` package. Then:

```
usermod -aG docker deploy
systemctl enable --now docker
```

## 5. Backup tools

```
apt-get install -y age curl git netcat-openbsd unzip
```

Ubuntu 24.04 has no `awscli` package. Install AWS CLI v2 from the official zip (the `aws` binary lands in `/usr/local/bin`; `backup.sh` needs v2 or v1, both work). On an ARM VM use `aarch64` instead of `x86_64`:

```
cd /tmp
curl -fsSLo awscliv2.zip https://awscli.amazonaws.com/awscli-exe-linux-x86_64.zip
unzip -q awscliv2.zip
./aws/install
aws --version
rm -rf aws awscliv2.zip
```

The `age` package of Ubuntu 24.04 is 1.1.1. It cannot encrypt to the post-quantum keys that `age-keygen` of age 1.4 or newer makes by default; see "Backups" in `docs/deploy.md` for how to make a compatible key.

**Required: protect the backups bucket.** In the provider's console, create a bucket (or key) used only for backups and turn on object lock (or versioning plus a lifecycle rule that keeps non-current versions) with a retention of at least 8 weeks, before the first backup runs. The backup key lives on this VM; without the lock, anyone who takes over the VM can delete every backup with it. The age private key stays offline. Optionally create a free healthchecks.io check (period 1 day) and keep its ping URL for `BACKUP_HEALTHCHECK_URL` in `deploy/.env` (docs/deploy.md, "Backups").

**Production settings of the backups bucket (Hetzner, Finland); the privacy page says "at most about 9 weeks" because of them:** object lock with a retention of exactly 56 days; a lifecycle rule that deletes noncurrent (old) versions 1 day after they become noncurrent; `backup.sh` keeps 14 daily and 8 weekly copies. A deleted post is therefore gone from the last copy after about 9 weeks (8 weeks of weekly copies plus the lock). If you change any of these, update the "How long we keep data" section of the privacy page (`docs/privacy-page.md`).

## 6. Production marker and database volume

As root, once. The marker tells the dev `make db-*` targets (`db-nuke`, `db-rebuild`, `db-reset`, `db-drop-stale`, `db-seed`) that this machine is production, so they refuse to run here. The volume is created by hand because `deploy/compose.yml` declares it `external`: compose never creates it and `docker compose down -v` can never delete it.

```
install -d -m 755 -o root -g root /etc/gde-je-macker
install -m 644 -o root -g root /dev/null /etc/gde-je-macker/production
docker volume create gdm_pgdata
```

Check: `ls -l /etc/gde-je-macker/production` (owner root) and `docker volume ls | grep gdm_pgdata`.

## 7. Get the code and the secrets in place

As `deploy`:

```
sudo install -d -o deploy -g deploy /opt/gde-je-macker     # or: mkdir with sudo, then chown
git clone <repository-url> /opt/gde-je-macker
cd /opt/gde-je-macker
cp .env.example deploy/.env
chmod 600 deploy/.env
nano deploy/.env
```

## 8. Automatic deploys: the forced-command key (after the first manual deploy)

Needed once the first deploy works and you want releases from GitHub (docs/deploy.md, "Automatic deploys", has the whole owner setup). As `deploy`:

```
sudo apt-get install -y util-linux     # flock (already there on Debian and Ubuntu)
chmod +x /opt/gde-je-macker/deploy/deploy.sh
nano /home/deploy/.ssh/authorized_keys
```

Add this single line for the GitHub deploy key (public part only; your own key line stays as it is):

```
command="/opt/gde-je-macker/deploy/deploy.sh --forced",restrict ssh-ed25519 AAAA... gdm-github-deploy
```

`restrict` turns off the shell, terminal, port and agent forwarding, so this key can do exactly one thing: run `deploy.sh`, which accepts one 40-character commit id on `origin/main` and rejects everything else. The `deploy` user's Docker access is root-equivalent, which is why the script, not the key, is the boundary: review changes to `deploy/deploy.sh` like security code. Check from your machine: `ssh -i gdm-deploy deploy@<host> 'rm -rf /'` must print `REJECTED` and exit 2.

Continue with `docs/deploy.md` ("First deploy"). DNS: create an A (and AAAA) record for the domain pointing at the VM before the first start, otherwise Caddy cannot get a certificate.
