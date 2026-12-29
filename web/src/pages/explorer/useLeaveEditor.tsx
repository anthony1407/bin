import { useState } from "react";
import { useBlocker } from "react-router";
import { unsavedEdits } from "../../lib/unsaved";
import { Button, Modal } from "../../components/ui";

/** Asks before something that would lose text being edited; `dialog` has to be rendered. */
export function useLeaveEditor(closeDrawer: () => void) {
  // Text being edited is lost by closing the drawer, showing something else in
  // it, or leaving the folder or the page: ask first.
  const [leaving, setLeaving] = useState<{ go: () => void } | null>(null);
  const leaveEditor = (go: () => void) => (unsavedEdits.list().length > 0 ? setLeaving({ go }) : go());
  const blocker = useBlocker(
    ({ currentLocation: from, nextLocation: to }) => unsavedEdits.list().length > 0 && (from.pathname !== to.pathname || from.search !== to.search),
  );

  const dialog = (
    <Modal
      open={leaving !== null || blocker.state === "blocked"}
      onClose={() => {
        setLeaving(null);
        blocker.reset?.();
      }}
      title="Discard your changes?"
      footer={
        <>
          <Button
            onClick={() => {
              setLeaving(null);
              blocker.reset?.();
            }}
          >
            Keep editing
          </Button>
          <Button
            variant="danger"
            onClick={() => {
              setLeaving(null);
              if (leaving) leaving.go();
              else closeDrawer();
              blocker.proceed?.();
            }}
          >
            Discard changes
          </Button>
        </>
      }
    >
      <p className="text-sm">You would lose {unsavedEdits.list().join(" and ")}. They are not saved yet.</p>
    </Modal>
  );
  return { leaveEditor, dialog };
}
