import { once } from 'node:events';
import { createFakeCpaServer } from '../../fake-cpa.mjs';
import { closeServer } from '../lifecycle.mjs';
import { createFakeCpaClient, createLendingControl } from './client.mjs';
import { createLendingControlServer } from './control.mjs';

/**
 * A fake CPA and its control door, without the application.
 *
 * A Node test that only needs the gateway side (what a write did, what the clock
 * moved, what a restart kept) starts here instead of building a binary. A suite
 * that drives the console against the experience environment gets the same
 * control client from that environment's `controlURL`.
 */
export async function startLendingHarness({ fixture = 'managedBatch', lendingOnly = true, ...fakeCpaOptions } = {}) {
  const fakeCpa = createFakeCpaServer({ lendingFixture: fixture, lendingOnly, ...fakeCpaOptions });
  fakeCpa.server.listen(0, '127.0.0.1');
  await once(fakeCpa.server, 'listening');
  const controlServer = createLendingControlServer({ fakeCpa });
  controlServer.listen(0, '127.0.0.1');
  await once(controlServer, 'listening');

  const cpaURL = `http://127.0.0.1:${fakeCpa.server.address().port}`;
  const controlURL = `http://127.0.0.1:${controlServer.address().port}`;
  return {
    fakeCpa,
    cpaURL,
    controlURL,
    client: createFakeCpaClient({ baseURL: cpaURL }),
    control: createLendingControl({ baseURL: controlURL }),
    async stop() {
      // Abandon held responses and restore seeded numbers before the sockets go;
      // otherwise a held write keeps the gateway's close waiting forever.
      fakeCpa.fixture.restart();
      await closeServer(controlServer);
      await closeServer(fakeCpa.server);
    },
  };
}
