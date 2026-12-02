# The Beautiful Pen Integrated Services Limited

## Project Structure

- `frontend/` — HTML website, logos, Open Graph preview image, robots.txt and sitemap.xml
- `backend/` — Go HTTP server, API, Formspree email delivery and `.env.example`
- `backend/data/` — private enquiry submissions (`submissions.jsonl`)

## Run Locally

```sh
cd backend
go run main.go
```

Open: http://localhost:8080

Health check: http://localhost:8080/api/health

## Production Build

```sh
go build -o backend/server ./backend
```

Run:

```sh
./backend/server
```

## Deploy to Render

The repository includes a `render.yaml` Blueprint for deploying the website and Go API together as one web service.

1. Push this repository to GitHub (or make sure your latest changes are pushed).
2. Sign in to [Render](https://render.com/) and choose **New +** → **Blueprint**.
3. Connect your GitHub account if prompted, then select this repository and the branch you want to deploy.
4. Render will detect `render.yaml`. Review the service settings and choose **Apply** to create and deploy the `beautiful-pen` service.
5. Wait for the deploy to finish. Open the `onrender.com` URL shown on the service page.
6. Confirm the site loads, then check `https://YOUR-SERVICE.onrender.com/api/health`. A healthy service returns `{"success":true,"message":"Backend online"}`.
7. Test the enquiry form. The server sends enquiries to the configured Formspree form; verify that form is active and its recipient email is confirmed in Formspree.

Render supplies the `PORT` environment variable automatically. The Formspree endpoint is currently configured in the application, so no additional Render environment variables are required. If you change the Formspree form, update `FormspreeEndpoint` in `backend/main.go` and redeploy.

The free web service may spin down after inactivity, so its first request after a quiet period can take longer. Files written to the service's local filesystem, including `backend/data/submissions.jsonl`, are not persistent across redeploys or restarts. Formspree is the enquiry delivery mechanism; use persistent storage if retaining those local submission records is required.

## Website Estimator

The estimator in `frontend/index.html` provides a planning range based on project area, finish level and the configured per-square-metre rate. These rates are not live market prices and should be checked against current material costs before being relied on. Fencing and renovation request a direct quote until confirmed rates are added to `projectRatesPerSqm`; a `null` rate keeps a service in quote-only mode.

## Email Setup

The enquiry form sends submissions through Formspree:

`https://formspree.io/f/xeagwrzv`

Copy `backend/.env.example` to `backend/.env` if needed. The server loads `backend/.env` automatically on startup.

The `TARGET_EMAIL` value is for display and record purposes. Formspree delivery is determined by the email address and settings configured for the Formspree form.

## CEO AI Contract Drafter (`/admin`)

The server provides a password-protected CEO workspace at `/admin` (or `/admin/contract`) to load recent website enquiries and draft construction or technical service contracts using Google Gemini.

Set these environment variables in `backend/.env` locally or in your Render service **Environment** settings (never commit real secrets to Git):

- `ADMIN_PASSWORD` — password required to unlock `/admin` and `/api/admin/*`
- `GEMINI_API_KEY` — Gemini API key from Google AI Studio (`aistudio.google.com`)
- `GEMINI_MODEL` — optional model override (defaults to `gemini-2.5-flash`)

## API

`POST /api/contact`

```json
{
  "name": "Customer Name",
  "phone": "08000000000",
  "email": "customer@example.com",
  "subject": "Residential Home Build",
  "message": "Project details"
}
```
