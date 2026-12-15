# Development guide

## Prerequisites

- Node.js 24.5 or later in the Node 24 series. Use the repository pin in `.nvmrc` (24.24.0) with npm 11.21.3 to match the release workflow.
- Go 1.27.5 and [Mage](https://magefile.org/) to match the backend release build. The `go.mod` minimum is Go 1.27.4 so Grafana's source validator can analyze the plugin with its current toolchain.
- Docker Compose for the provisioned Grafana environment.

See the [October 2026 verification report](toolchain-upgrade-2026-10-08.md) for the previous toolchain upgrade.

```bash
git clone https://github.com/istSOS/supsi-istsos4-grafana.git
cd supsi-istsos4-grafana/supsi-istsos4
npm ci
go install github.com/magefile/mage@v1.17.2
```

Ensure the Go binary directory is on your `PATH` so that `mage` is available.

## Build and check

Run from `supsi-istsos4/`:

```bash
npm run typecheck
npm run lint
npm run test:ci
go test ./pkg/...
npm run build
mage buildAll
```

The frontend and platform-specific backend executables are written to `dist/`. The webpack build copies `src/README.md` into `dist/README.md`; this is the documentation included in the release and used for the Grafana catalog.

## Run the provisioned review environment

```bash
npm run server
```

This runs `docker compose up --build`, building both frontend and backend inside Docker. Open [localhost:3010](http://localhost:3010) and sign in with `admin` / `admin` on a fresh instance. The data source and review dashboard are provisioned automatically. See the [review instructions](../provisioning/README.md).

To try another Grafana version:

```bash
GRAFANA_VERSION=10.4.0 docker compose up --build
```

The default version is 11.5.3. Verify the advertised minimum version as well as the Grafana version targeted by the submission.

## Iterate locally

Run `npm run dev` to watch frontend changes. Rebuild the backend with `mage buildAll` after Go changes. For an existing Grafana installation, install the contents of `dist/` under a plugin directory named `supsi-istsos4-datasource`, allow this unsigned plugin during development, and restart Grafana after replacing backend binaries.

The review container contains a built copy of the plugin. Run `docker compose up --build` again to load changed source code.

## Browser tests

With the review Grafana running:

```bash
npx playwright install chromium
GRAFANA_URL=http://localhost:3010 npm run e2e
```

See `playwright.config.ts` for authentication and project settings. The browser specs cover the actual SensorThings configuration, connection validation, query editing, and table results. Connection and result checks use the API URL in `provisioning/datasources/datasources.yml`, which must be reachable and contain Things. Changes to the configuration or query editor should also be reflected in the screenshots under `src/img/` before submission.
