Hi Esteban,

Thank you for moving our submission forward and for explaining the required architectural changes. We have implemented them, following the backend data source guidance you provided, and updated the submission to version 1.1.2.

The plugin now uses Grafana's standard backend query mechanism:

- The frontend data source extends `DataSourceWithBackend` and delegates data queries to the backend.
- The backend `QueryData` handler queries the real SensorThings API. The fixed placeholder frame has been removed.
- Query construction, API requests, pagination—including expanded Observations—and data-frame transformation now run in the Go backend.
- Anonymous and OAuth2 authentication are handled by the backend. The custom `CallResource` proxy and the `plugin.json` proxy routes have been removed.
- Dashboard, Explore, variable, and alert queries use the backend query path, so alert evaluations query the real API rather than placeholder data. Save & Test also checks connectivity to the configured API.

The updated frontend and backend implementations are available here:

- https://github.com/istSOS/supsi-istsos4-grafana/blob/aed639e1c686c810f481b93f9f1ffd586a2f3a35/supsi-istsos4/src/datasource.ts
- https://github.com/istSOS/supsi-istsos4-grafana/blob/aed639e1c686c810f481b93f9f1ffd586a2f3a35/supsi-istsos4/pkg/plugin/datasource.go

We also updated the official development scaffold to `@grafana/create-plugin` 7.12.1, Node.js to 22.23.3, and the Grafana Go SDK to 0.297.0 with Go 1.26.8. All 34 frontend tests, backend tests, browser checks, and production builds pass. The source-map packaging issue has been corrected; the latest submission report no longer flags it.

However, the latest automated checks still block review because of two high-severity vulnerabilities in transitive development dependencies:

- `braces` 3.0.3 — CVE-2026-93687, through Jest and eslint-webpack-plugin via micromatch.
- `basic-ftp` 5.3.1 — CVE-2026-102990, through the official `@grafana/sign-plugin` dependency chain: proxy-agent → pac-proxy-agent → get-uri → basic-ftp.

These findings appear to originate from dependencies used by the official Grafana development tooling, and updating to the current scaffold did not remove them. We do not currently know how to resolve them while retaining the supported tooling. We have kept the findings visible and have not excluded or suppressed them.

Could you advise which supported toolchain versions or official remediation steps we should use? If the upstream tooling remains affected, what review procedure should we follow to continue with the submission?

Best regards,
Daniele
