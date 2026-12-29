// What would be lost by leaving: text not saved yet, files still uploading.

export class Unsaved {
  private kept = new Map<unknown, string>();

  /** Notes that leaving loses `what`, or, without it, no longer does. */
  set(owner: unknown, what?: string) {
    if (what) this.kept.set(owner, what);
    else this.kept.delete(owner);
  }

  /** What leaving would lose; empty: nothing. */
  list(): string[] {
    return [...new Set(this.kept.values())];
  }
}

// For the whole page: closing it (main.tsx) and signing out ask about both,
// moving inside the panel about the edits.
export const unsavedEdits = new Unsaved();
export const runningUploads = new Unsaved();
