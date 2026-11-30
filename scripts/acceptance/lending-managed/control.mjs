import http from 'node:http';

/**
 * The JSON control surface over one in-process fake CPA.
 *
 * The fake CPA is a library, so a Node test can call `fixture` directly; the
 * experience environment runs it beside a built application and needs an HTTP
 * door. Both answer the same routes, so a suite written against the environment
 * can also run in-process, and neither surface has to be reimplemented.
 *
 * Every route is unauthenticated and bound to loopback by its callers: it moves a
 * fixture clock, never the operator's data.
 */

export class ControlError extends Error {
  constructor(status, message) {
    super(message);
    this.name = 'ControlError';
    this.status = status;
  }
}

const isFiniteNumber = (value) => typeof value === 'number' && Number.isFinite(value);

/**
 * Handles one control request. Returns a payload, or null when the route is not
 * one of the fake CPA's own (an extra route belongs to the host).
 */
export function fakeCpaControl(fakeCpa, method, path, body = {}) {
  const { fixture, requests } = fakeCpa;
  switch (`${method} ${path}`) {
    case 'GET /clock':
      return { nowMS: fixture.now() };
    case 'POST /clock': {
      if (isFiniteNumber(body?.nowMS)) return { nowMS: fixture.setClock(body.nowMS) };
      if (isFiniteNumber(body?.advanceMs)) return { nowMS: fixture.advanceClock(body.advanceMs) };
      throw new ControlError(400, 'clock needs a finite nowMS or advanceMs');
    }
    case 'POST /clock/reset':
      return { nowMS: fixture.resetClock() };
    case 'POST /priority': {
      if (typeof body?.name !== 'string' || body.name === '') throw new ControlError(400, 'priority needs a credential name');
      if (!isFiniteNumber(body.priority)) throw new ControlError(400, 'priority needs a finite number');
      if (!fixture.setPriority(body.name, body.priority)) throw new ControlError(404, `unknown credential: ${body.name}`);
      return { name: body.name, priority: body.priority };
    }
    case 'GET /control-writes':
      return { writes: fixture.controlWrites() };
    case 'POST /refill': {
      if (typeof body?.name !== 'string' || body.name === '') throw new ControlError(400, 'refill needs a credential name');
      const refilled = fixture.refill(body.name);
      if (!refilled) throw new ControlError(404, `unknown credential, or it has no long window: ${body.name}`);
      return refilled;
    }
    case 'POST /restart':
      return { restored: fixture.restart() };
    case 'POST /listen': {
      if (typeof body?.up !== 'boolean') throw new ControlError(400, 'listen needs up: true or false');
      // Refusing connections is a state of the listener, not a rule: the route
      // resolves once the same port either stopped accepting or accepts again.
      return fixture.setListening(body.up).then((port) => ({ listening: body.up, port }));
    }
    case 'GET /write-rules':
      return { rules: fixture.writeRules() };
    case 'PUT /write-rules': {
      if (!Array.isArray(body?.rules)) throw new ControlError(400, 'write-rules needs a rules array');
      fixture.setWriteRules(body.rules);
      return { rules: fixture.writeRules() };
    }
    case 'POST /write-rules': {
      if (body?.rule == null || typeof body.rule !== 'object') throw new ControlError(400, 'write-rules needs a rule object');
      fixture.addWriteRule(body.rule);
      return { rules: fixture.writeRules() };
    }
    case 'DELETE /write-rules':
      fixture.clearWriteRules();
      return { rules: [] };
    case 'GET /read-rules':
      return { rules: fixture.readRules() };
    case 'PUT /read-rules': {
      if (!Array.isArray(body?.rules)) throw new ControlError(400, 'read-rules needs a rules array');
      fixture.setReadRules(body.rules);
      return { rules: fixture.readRules() };
    }
    case 'POST /read-rules': {
      if (body?.rule == null || typeof body.rule !== 'object') throw new ControlError(400, 'read-rules needs a rule object');
      fixture.addReadRule(body.rule);
      return { rules: fixture.readRules() };
    }
    case 'DELETE /read-rules':
      fixture.clearReadRules();
      return { rules: [] };
    case 'POST /write-persistence': {
      if (typeof body?.name !== 'string' || body.name === '') throw new ControlError(400, 'write-persistence needs a credential name');
      fixture.setWritePersistence(body.name, body.durable !== false);
      return { name: body.name, durable: body.durable !== false };
    }
    case 'POST /write-counters/reset':
      fixture.resetWriteCounters();
      return { writeCount: fixture.writeCount() };
    case 'GET /requests':
      return { requests: requests.map((entry) => ({ ...entry })), writeCount: fixture.writeCount() };
    default:
      return null;
  }
}

const readJsonBody = async (request) => {
  const chunks = [];
  for await (const chunk of request) chunks.push(chunk);
  const text = Buffer.concat(chunks).toString('utf8');
  if (text.trim() === '') return {};
  try {
    return JSON.parse(text);
  } catch {
    throw new ControlError(400, 'control bodies must be JSON');
  }
};

/**
 * A control server for one fake CPA. `extraRoutes` are keyed `METHOD /path` and
 * run before the fixture's own routes, which is how the experience environment
 * adds its reseseed/status endpoints without forking the list above.
 */
export function createLendingControlServer({ fakeCpa, extraRoutes = {} } = {}) {
  if (!fakeCpa?.fixture) throw new Error('createLendingControlServer needs a fake CPA handle');
  const handler = async (request, response) => {
    const url = new URL(request.url, 'http://lending-control.local');
    const send = (status, payload) => {
      response.writeHead(status, { 'Content-Type': 'application/json; charset=utf-8' });
      response.end(JSON.stringify(payload));
    };
    try {
      const body = await readJsonBody(request);
      const route = `${request.method} ${url.pathname}`;
      if (Object.prototype.hasOwnProperty.call(extraRoutes, route)) {
        const result = await extraRoutes[route]({ body, url });
        send(result?.status ?? 200, result?.payload ?? {});
        return;
      }
      const payload = await fakeCpaControl(fakeCpa, request.method, url.pathname, body);
      if (payload == null) throw new ControlError(404, `unknown control route: ${route}`);
      send(200, payload);
    } catch (error) {
      send(error instanceof ControlError ? error.status : 500, { error: String(error?.message ?? error) });
    }
  };
  return http.createServer((request, response) => {
    handler(request, response).catch((error) => {
      response.destroy(error);
    });
  });
}
