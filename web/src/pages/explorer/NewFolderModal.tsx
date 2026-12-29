import { useState } from "react";
import { api } from "../../api";
import { Button, errorText, Field, Input, Modal, useToast } from "../../components/ui";

export function NewFolderModal({
  open,
  onClose,
  bucket,
  prefix,
  onCreated,
}: {
  open: boolean;
  onClose: () => void;
  bucket: string;
  prefix: string;
  onCreated: (prefix: string) => void;
}) {
  const [name, setName] = useState("");
  const toast = useToast();

  async function createFolder() {
    const folder = name.trim().replace(/^\/+|\/+$/g, "");
    if (!folder) return;
    try {
      await api.createFolder(bucket, prefix + folder + "/");
      onClose();
      setName("");
      onCreated(prefix + folder + "/");
    } catch (e) {
      toast("error", errorText(e));
    }
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      title="New folder"
      footer={
        <>
          <Button onClick={onClose}>Cancel</Button>
          <Button variant="primary" disabled={!name.trim()} onClick={createFolder}>
            Create folder
          </Button>
        </>
      }
    >
      <Field label="Folder name" hint={<span className="font-mono">{`${bucket}/${prefix}${name || "…"}/`}</span>}>
        <Input autoFocus value={name} onChange={(e) => setName(e.target.value)} onKeyDown={(e) => e.key === "Enter" && createFolder()} />
      </Field>
    </Modal>
  );
}
