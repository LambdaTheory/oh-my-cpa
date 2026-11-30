/**
 * N6: restart only the application process.
 *
 * The gateway and the data directory stay where they are, so what survives the
 * restart is exactly what the application wrote to disk. Stopping happens first:
 * a second process started while the first still holds the port cannot bind, and
 * the order is the whole point of the action. A fresh login replaces the session
 * cookie, because a stopped process may have dropped the one it issued.
 */
export async function restartApplication({ stop, launch, waitUntilReady, login }) {
  await stop();
  const appProcess = launch();
  try {
    await waitUntilReady();
    return { appProcess, session: await login() };
  } catch (error) {
    // The relaunch is abandoned rather than left half up: a process that failed
    // its readiness check would otherwise keep the port for the next attempt.
    try { appProcess.kill('SIGKILL'); } catch { /* it may have exited already */ }
    throw error;
  }
}
