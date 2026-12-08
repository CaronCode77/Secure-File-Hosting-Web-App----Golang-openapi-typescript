# Secure File Hosting Web Application

A web application for account registration, authenticated file uploads,
owner-managed folders, public/private file sharing, and file management.

This is a AI pair programming converted ComSci project.

## Current Stack

- **Backend:** Go 1.24+, standard-library `net/http` routing
- **Database:** PostgreSQL with `pgx` and versioned SQL migrations
- **Authentication:** JWT bearer tokens and Argon2id password hashing
- **File storage:** Private local storage; PostgreSQL stores file metadata only
- **Frontend:** React, TypeScript, and Vite
- **API types:** Generated from the OpenAPI contract with `openapi-typescript`,
  consumed through `openapi-fetch`

## Initial Stack

- **Backend**: Node.js & Express 5
- **Database**: DuckDB + UUID (Uniquie Identifier)
- **Auth**: JWT (jsonwebtoken) & bcryptjs for password hashing
- **File Uploads**: Multer
- **Frontend**: HTML, CSS, JavaScript

## Run locally

Requirements: Go 1.24+, Node.js 20+, npm, and Docker Compose (or a separately
running PostgreSQL instance).

1. Configure the application and generate a signing secret:

   ```sh
   cp .env.example .env
   openssl rand -base64 48
   ```

   Put the generated value on the `JWT_SECRET=` line in `.env`. The example
   database credentials are for local development only. Do not commit `.env`.

2. Start this branch's PostgreSQL database:

   ```sh
   docker compose up -d db
   docker compose ps
   ```

   This branch has its own Compose data volume, separate from the Fastify and
   FastAPI branches. If another local PostgreSQL container is using port `5432`,
   stop that container before starting this one.

3. Load the local settings and apply the database migration:

   ```sh
   set -a
   source .env
   set +a
   cd backend
   go mod download
   go run ./cmd/migrate
   ```

4. Start the API from the `backend/` directory:

   ```sh
   go run ./cmd/server
   ```

   The API listens on `http://localhost:8000`; its OpenAPI document is available
   at `http://localhost:8000/docs`; the OpenAPI contract is also served at
   `http://localhost:8000/openapi.yaml` and stored in
   `backend/internal/app/openapi.yaml`.

5. In another terminal, from the repository root, install and start the
   frontend:

   ```sh
   cd frontend
   npm ci
   npm run generate:api
   npm run dev
   ```

   Open `http://localhost:5173`. Vite proxies `/api` requests to the Go API.

## Run in GitHub Codespaces

Open the repository in a Codespace and use a terminal at the repository root.
Keep forwarded app and API ports private, especially when using real files or
account details.

1. Create the local environment file and generate a signing secret:

   ```sh
   cp .env.example .env
   openssl rand -base64 48
   ```

   Copy the generated value into `JWT_SECRET=` in `.env`. Do not commit `.env`.

2. Start PostgreSQL and wait for its health check:

   ```sh
   docker compose up -d db
   docker compose ps
   ```

3. In the first terminal, load settings, install Go dependencies, and migrate:

   ```sh
   set -a
   source .env
   set +a
   cd backend
   go mod download
   go run ./cmd/migrate
   ```

4. Start the Go API in that terminal:

   ```sh
   go run ./cmd/server
   ```

5. Open a second terminal at the repository root and start Vite:

   ```sh
   cd frontend
   npm ci
   npm run generate:api
   npm run dev -- --host 0.0.0.0
   ```

6. In VS Code's **Ports** panel, open forwarded port `5173` to use the app.
   Forward port `8000` if you want to call the API directly. The Vite proxy
   sends the frontend's API requests to the Go server inside the Codespace.

When finished, stop both development servers with `Ctrl+C`. Stop PostgreSQL
while preserving its saved data with `docker compose down` (do not add `-v`).

## Folders, files, and access

- Accounts are registered with a username, email, and password. Passwords are
  stored as Argon2id hashes; login returns a short-lived JWT.
- Users can create nested folders. Folder ownership is private to the account;
  another account cannot list, use, or delete those folders.
- Empty folders can be deleted. A folder containing files or child folders
  must be emptied first.
- Uploads accept PDF, MP4, JPG/JPEG, and PNG files up to 20 MB. The backend
  checks file signatures as well as file extensions and declared MIME types.
- Files are private by default. Owners can change visibility or delete only
  their own uploads.
- Signed-in users can list and download public files. Private files are
  downloadable only by their owner.
- PostgreSQL stores accounts, folder relationships, visibility, file size, MIME
  type, and generated storage keys. Raw file bytes stay under `uploads/`, outside
  the frontend's public assets.

This branch uses its own PostgreSQL schema and Compose volume. It does not
migrate or modify records from the Fastify or FastAPI branches.

## Commands

Run Go commands from `backend/` after loading `.env` as shown above.

| Command | Purpose |
|---|---|
| `go run ./cmd/migrate` | Apply unapplied SQL migrations |
| `go run ./cmd/server` | Run the Go API |
| `go test ./...` | Run Go tests |
| `go vet ./...` | Run Go static analysis |
| `cd frontend && npm run generate:api` | Regenerate TypeScript types from the OpenAPI contract |
| `cd frontend && npm run build` | Type-check and build the React frontend |
| `cd frontend && npm run dev` | Run the Vite development server |

## API

All API routes are under `/api`. Routes marked **Bearer JWT** require the
`Authorization: Bearer <token>` header.

| Method | Route | Auth | Description |
|---|---|---|---|
| GET | `/api/health` | No | Check API and database health |
| POST | `/api/auth/register` | No | Create an account |
| POST | `/api/auth/login` | No | Authenticate and receive a JWT |
| GET | `/api/me` | Bearer JWT | Get the current account |
| GET | `/api/folders` | Bearer JWT | List the current user's folders |
| POST | `/api/folders` | Bearer JWT | Create a folder or nested folder |
| DELETE | `/api/folders/{folder_id}` | Bearer JWT | Delete an empty owned folder |
| GET | `/api/files/public` | Bearer JWT | List public files |
| GET | `/api/files/mine` | Bearer JWT | List the current user's files |
| POST | `/api/files` | Bearer JWT | Upload a file, optionally into an owned folder |
| GET | `/api/files/{file_id}/content` | Bearer JWT | Download a public file or one owned by the user |
| PATCH | `/api/files/{file_id}/visibility` | Bearer JWT | Set visibility for an owned file |
| DELETE | `/api/files/{file_id}` | Bearer JWT | Delete an owned file |

`DATABASE_URL` and a `JWT_SECRET` of at least 32 bytes are required. Keep local
`.env` files and production secrets out of Git. For production, use HTTPS, a
managed PostgreSQL service, and durable private object storage with backups
rather than relying on the local `uploads/` directory.
