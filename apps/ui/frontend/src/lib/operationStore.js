// Zero-dependency Svelte-compatible store tracking the single active desktop
// operation ('parse' | 'rename' | 'backup' | 'restore' | 'thaw' | null).

export function isOtherOperationActive(active, opId) {
  return active !== null && active !== opId;
}

export function createOperationStore() {
  let current = null;
  const subscribers = new Set();

  function notify() {
    for (const run of subscribers) {
      run(current);
    }
  }

  return {
    subscribe(run) {
      subscribers.add(run);
      run(current);
      return () => {
        subscribers.delete(run);
      };
    },
    tryStart(opId) {
      if (typeof opId !== 'string' || opId.trim() === '' || current !== null) {
        return false;
      }
      current = opId;
      notify();
      return true;
    },
    finish(opId) {
      if (current !== opId) {
        return false;
      }
      current = null;
      notify();
      return true;
    },
  };
}

export const activeOperation = createOperationStore();
