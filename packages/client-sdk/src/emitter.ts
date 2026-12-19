/**
 * Multi-subscriber typed emitter. Unlike a single global callback, any number of listeners can
 * subscribe and unsubscribe independently, and a throwing listener never blocks the others.
 */
export class Emitter<Events extends object> {
  private map = new Map<keyof Events, Set<(p: any) => void>>();
  on<K extends keyof Events>(type: K, fn: (p: Events[K]) => void): () => void {
    let set = this.map.get(type);
    if (!set) this.map.set(type, (set = new Set()));
    set.add(fn);
    return () => set!.delete(fn);
  }
  emit<K extends keyof Events>(type: K, payload: Events[K]): void {
    for (const fn of [...(this.map.get(type) ?? [])]) {
      try {
        fn(payload);
      } catch (err) {
        queueMicrotask(() => {
          throw err;
        });
      }
    }
  }
}
