# The Beautiful Pen Integrated Services Limited

## Project Structure

- `frontend/` — HTML website, favicon, robots.txt and sitemap.xml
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

## Email Setup

The enquiry form sends submissions through Formspree:

`https://formspree.io/f/xeagwrzv`

Copy `backend/.env.example` to `backend/.env` if needed. The server loads `backend/.env` automatically on startup.

The `TARGET_EMAIL` value is for display and record purposes. Formspree delivery is determined by the email address and settings configured for the Formspree form.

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
