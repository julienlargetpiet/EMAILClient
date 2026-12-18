
<p align="center">
  <img src="logo/mascotte.png" alt="Logo" width="220">
</p>


A lightweight, self-hosted webmail client written in Go. EMAILClient connects to existing IMAP and SMTP servers and provides a minimal, responsive web interface without requiring a separate database.

## Features

- Mailbox management, search and pagination (100 messages per page).
- Read, compose, reply, forward and save drafts.
- Attachments, inline images and attachment previews.
- Bulk actions, read/unread status and message flagging.
- HTML email sanitization, sandboxed rendering and remote images blocked by default.
- Persistent IMAP connection pool, session-based authentication and graceful shutdown.
- Light and dark themes.

## Requirements

- Go (version specified in `go.mod`).
- An existing IMAP server with TLS and an SMTP server with STARTTLS (e.g. Dovecot and Postfix).
- For production: Linux, NGINX, systemd, a domain name and a TLS certificate.

## Configuration

Create a `.env` file in the project root:

```dotenv
IMAP_HOST=mail.example.com
IMAP_PORT=993
IMAP_USER=user@example.com
IMAP_PASSWORD=your-imap-password

SMTP_HOST=mail.example.com
SMTP_PORT=587
SMTP_USER=user@example.com
SMTP_PASSWORD=your-smtp-password

WEB_USER=admin
WEB_PASSWORD=your-unique-web-password
WEB_ORIGIN=http://127.0.0.1:8084
WEB_COOKIE_SECURE=false
```

Use a strong web password distinct from the mail password. Keep `.env` out of version control and restrict its permissions.

```bash
chmod 600 .env
go run .
```

Open <http://127.0.0.1:8084> (or `/login`). The web server binds to the loopback interface.

## Production deployment

The following example assumes Debian, an existing NGINX installation, the project at `/var/www/EMAILClient`, and a DNS A record for `webmail.example.com` pointing to the server. Replace the example hostname throughout.

### 1. Build and create a dedicated user

```bash
cd /var/www/EMAILClient
go build -o emailclient .

sudo useradd --system --user-group --no-create-home \
    --shell /usr/sbin/nologin emailclient

sudo chown -R root:emailclient /var/www/EMAILClient
sudo chmod 750 /var/www/EMAILClient
sudo chmod 750 /var/www/EMAILClient/emailclient
sudo chmod 640 /var/www/EMAILClient/.env
sudo chmod -R g+rX /var/www/EMAILClient/templates /var/www/EMAILClient/static

sudo install -d \
    -o emailclient \
    -g emailclient \
    -m 700 \
    /var/lib/emailclient

```

The service runs without root privileges and needs only read access to the application files. The temporary directory remains writable for attachment processing.

### 2. Configure the production environment

Set the following values in `/var/www/EMAILClient/.env`:

```dotenv
WEB_ORIGIN=https://webmail.example.com
WEB_COOKIE_SECURE=true
```

`WEB_ORIGIN` must match the browser's public origin exactly, without a trailing slash. The Go listener remains `127.0.0.1:8084`; do not expose this port publicly.

### 3. Obtain a TLS certificate

Create a temporary HTTP virtual host in `/etc/nginx/sites-available/emailclient`:

```nginx
server {
    listen 80;
    server_name webmail.example.com;

    location ^~ /.well-known/acme-challenge/ {
        root /var/www/letsencrypt;
        try_files $uri =404;
    }

    location / {
        return 503;
    }
}
```

Enable the site and request a certificate (requires Certbot and publicly accessible port 80):

```bash
sudo mkdir -p /var/www/letsencrypt
sudo ln -s /etc/nginx/sites-available/emailclient /etc/nginx/sites-enabled/emailclient
sudo nginx -t && sudo systemctl reload nginx

sudo certbot certonly --webroot \
    -w /var/www/letsencrypt \
    -d webmail.example.com
```

Certbot's webroot mode does not modify NGINX configuration files. Do not enable the TLS virtual host until the certificate exists.

### 4. Configure NGINX

Replace the temporary virtual host with the following complete configuration, in the same file:

```nginx
# Rate-limit login POST requests only (http context).
map $request_method $emailclient_login_key {
    default "";
    POST $binary_remote_addr;
}

limit_req_zone $emailclient_login_key zone=emailclient_login:10m rate=5r/m;

server {
    listen 80;
    server_name webmail.example.com;

    location ^~ /.well-known/acme-challenge/ {
        root /var/www/letsencrypt;
        try_files $uri =404;
    }

    location / {
        return 301 https://webmail.example.com$request_uri;
    }
}

server {
    listen 443 ssl;
    server_name webmail.example.com;

    ssl_certificate /etc/letsencrypt/live/webmail.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/webmail.example.com/privkey.pem;
    ssl_protocols TLSv1.2 TLSv1.3;

    access_log /var/log/nginx/emailclient.access.log;
    error_log /var/log/nginx/emailclient.error.log;

    server_tokens off;
    client_max_body_size 18m;
    client_header_timeout 10s;
    client_body_timeout 120s;

    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $remote_addr;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header Connection "";

    proxy_connect_timeout 5s;
    proxy_send_timeout 120s;
    proxy_read_timeout 180s;

    add_header X-Frame-Options SAMEORIGIN always;

    location = / {
        return 302 /inbox;
    }

    location = /login {
        limit_req zone=emailclient_login burst=3 nodelay;
        limit_req_status 429;
        proxy_pass http://127.0.0.1:8084;
    }

    location / {
        proxy_pass http://127.0.0.1:8084;
    }
}
```

The `map` and `limit_req_zone` directives must be in the `http` context, outside the `server` blocks. The Debian `sites-enabled` include normally provides this context. Login requests are rate-limited per IP.

```bash
sudo nginx -t && sudo systemctl reload nginx
```

Ensure Certbot automatic renewal is enabled and NGINX is reloaded after renewal. If no equivalent deployment hook exists, create `/etc/letsencrypt/renewal-hooks/deploy/reload-nginx.sh`:

```sh
#!/bin/sh
nginx -t && systemctl reload nginx
```

```bash
sudo chmod +x /etc/letsencrypt/renewal-hooks/deploy/reload-nginx.sh
sudo certbot renew --dry-run
```

### 5. Create the systemd service

Create `/etc/systemd/system/emailclient.service`:

```ini
[Unit]
Description=EMAILClient Webmail
After=network-online.target dovecot.service postfix.service
Wants=network-online.target

[Service]
Type=simple
User=emailclient
Group=emailclient
WorkingDirectory=/var/www/EMAILClient
ExecStart=/var/www/EMAILClient/emailclient

Restart=always
RestartSec=5s
KillSignal=SIGTERM
TimeoutStopSec=45s

NoNewPrivileges=true
PrivateTmp=true
PrivateDevices=true
ProtectSystem=strict
ProtectHome=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictSUIDSGID=true
UMask=0077

[Install]
WantedBy=multi-user.target
```

The working directory is required for `.env`, templates and static assets. Systemd sends `SIGTERM` for graceful shutdown, with a 45-second stop timeout allowing for the application's 30-second shutdown deadline.

Enable and start the service:

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now emailclient
sudo systemctl status emailclient
```

Open `https://webmail.example.com` and log in.

### Maintenance

```bash
# Follow application logs
sudo journalctl -u emailclient -f

# Restart after configuration changes
sudo systemctl restart emailclient

# Rebuild after a source update (as the deployment administrator)
cd /var/www/EMAILClient
go build -o emailclient .
sudo systemctl restart emailclient
```

Sessions are stored in memory and invalidated on restart. Emails and mailboxes are stored on the IMAP server, not in EMAILClient.


