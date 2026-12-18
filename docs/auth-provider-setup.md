# Authentication Provider Setup

This guide covers configuring OAuth providers and SMTP for iamhero.dev authentication.

## Callback URL Pattern

All OAuth providers use the pattern: `{APP_BASE_URL}/auth/{provider}/callback`

| Environment | Base URL | Example Callback |
|---|---|---|
| Local dev | `http://localhost:3000` | `http://localhost:3000/auth/github/callback` |
| Staging | `https://staging.iamhero.dev` | `https://staging.iamhero.dev/auth/github/callback` |
| Production | `https://iamhero.dev` | `https://iamhero.dev/auth/github/callback` |

## GitHub OAuth App

1. Go to **Settings > Developer settings > OAuth Apps > New OAuth App**
2. Set **Authorization callback URL** to `{APP_BASE_URL}/auth/github/callback`
3. Copy Client ID and Client Secret

```env
GITHUB_CLIENT_ID=your_client_id
GITHUB_CLIENT_SECRET=your_client_secret
```

## Google OAuth Client

1. Go to **Google Cloud Console > APIs & Services > Credentials > Create OAuth client ID**
2. Select **Web application**
3. Add **Authorized redirect URI**: `{APP_BASE_URL}/auth/google/callback`
4. Copy Client ID and Client Secret

```env
GOOGLE_CLIENT_ID=your_client_id
GOOGLE_CLIENT_SECRET=your_client_secret
```

## Apple Sign-In

1. Go to **Apple Developer Portal > Certificates, Identifiers & Profiles**
2. Create a **Services ID** with Sign In with Apple enabled
3. Configure **Return URLs**: `{APP_BASE_URL}/auth/apple/callback`
4. Create a **Key** with Sign In with Apple capability
5. Download the private key `.p8` file

```env
APPLE_CLIENT_ID=your_service_id
APPLE_TEAM_ID=your_team_id
APPLE_KEY_ID=your_key_id
APPLE_PRIVATE_KEY_PATH=/path/to/AuthKey.p8
```

## SMTP Configuration

SMTP is required for magic link email delivery in production. In development, magic links are logged to the console.

### Generic SMTP

```env
SMTP_HOST=smtp.example.com
SMTP_PORT=587
SMTP_USERNAME=your_username
SMTP_PASSWORD=your_password
SMTP_FROM_ADDRESS=noreply@iamhero.dev
SMTP_FROM_NAME=iamhero.dev
```

### SendGrid

```env
SMTP_HOST=smtp.sendgrid.net
SMTP_PORT=587
SMTP_USERNAME=apikey
SMTP_PASSWORD=SG.your_api_key
SMTP_FROM_ADDRESS=noreply@iamhero.dev
```

### AWS SES

```env
SMTP_HOST=email-smtp.us-east-1.amazonaws.com
SMTP_PORT=587
SMTP_USERNAME=your_ses_smtp_username
SMTP_PASSWORD=your_ses_smtp_password
SMTP_FROM_ADDRESS=noreply@iamhero.dev
```

### Mailgun

```env
SMTP_HOST=smtp.mailgun.org
SMTP_PORT=587
SMTP_USERNAME=postmaster@your-domain.mailgun.org
SMTP_PASSWORD=your_mailgun_password
SMTP_FROM_ADDRESS=noreply@iamhero.dev
```

## Environment Variables Reference

| Variable | Required | Default | Description |
|---|---|---|---|
| `APP_BASE_URL` | Yes | `http://localhost:3000` | Base URL for callback URLs (no trailing slash) |
| `GITHUB_CLIENT_ID` | No | | GitHub OAuth App Client ID |
| `GITHUB_CLIENT_SECRET` | No | | GitHub OAuth App Client Secret |
| `GOOGLE_CLIENT_ID` | No | | Google OAuth Client ID |
| `GOOGLE_CLIENT_SECRET` | No | | Google OAuth Client Secret |
| `APPLE_CLIENT_ID` | No | | Apple Services ID |
| `APPLE_TEAM_ID` | No | | Apple Developer Team ID |
| `APPLE_KEY_ID` | No | | Apple Sign-In Key ID |
| `APPLE_PRIVATE_KEY_PATH` | No | | Path to Apple `.p8` private key |
| `SMTP_HOST` | No | | SMTP server hostname |
| `SMTP_PORT` | No | `587` | SMTP server port |
| `SMTP_USERNAME` | No | | SMTP username |
| `SMTP_PASSWORD` | No | | SMTP password |
| `SMTP_FROM_ADDRESS` | No | | Email sender address |
| `SMTP_FROM_NAME` | No | `iamhero.dev` | Email sender display name |
