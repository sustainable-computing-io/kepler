# Redfish Development

The development setups run `sushy-static`, a [sushy-tools](https://docs.openstack.org/sushy-tools/latest/) Redfish emulator that serves the BMC responses in [`hack/mockups/public-rackmount`](../../hack/mockups/public-rackmount).

- **Docker Compose**: `docker compose up --build -d` in `compose/dev` starts the emulator with Kepler. [`compose/dev/kepler-dev/etc/kepler/redfish.yaml`](../../compose/dev/kepler-dev/etc/kepler/redfish.yaml) points Kepler at it.
- **Kubernetes**: build [`hack/Dockerfile.sushy-static`](../../hack/Dockerfile.sushy-static) as `localhost:5001/kepler-sushy-static:latest`, then uncomment the `sushy-static` resources and the Redfish patch in [`manifests/k8s/kustomization.yaml`](../../manifests/k8s/kustomization.yaml).
- **Unit tests**: [`internal/platform/redfish/testutil`](../../internal/platform/redfish/testutil) provides a mock BMC server. Run `make test TEST_PKGS=./internal/platform/redfish/...`.

See [EP-001](proposal/EP-001-redfish-support.md) for the design.
