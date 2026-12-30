"use client";

import * as React from "react";

import {
  DownloadIcon,
  EyeIcon,
  FileIcon,
  FolderIcon,
  FolderPlusIcon,
  HardDriveIcon,
  PencilIcon,
  RefreshCwIcon,
  SaveIcon,
  Trash2Icon,
  UploadIcon,
} from "lucide-react";
import { toast } from "sonner";

import { StorageBulkBar, StorageBulkDeleteDialog, StorageTransferDialog } from "@/components/storage-bulk-dialogs";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Sheet, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { useQueryState } from "@/hooks/use-query-state";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatBytes, formatShortDateTime } from "@/lib/format";
import type { WorkspaceEntry, WorkspaceFile } from "@/lib/types";
import { cn } from "@/lib/utils";

import {
  downloadFile,
  WorkspaceDocumentPreview,
  WorkspaceImagePreview,
  WorkspaceNoPreview,
  WorkspacePresentationPreview,
  WorkspaceSpreadsheetPreview,
  WorkspaceTailPreview,
  WorkspaceTextPreview,
} from "./_components/file-preview";
import { workspaceImageType, workspaceOfficePreviewType, workspacePreviewKind } from "./_state/file-preview";
import {
  initialWorkspacePageState,
  type WorkspaceEditorMode,
  workspacePageReducer,
} from "./_state/workspace-page.reducer";

/**
 * What the file sheet shows: an image, the text preview and editor, the end of
 * a file over the server's read limit, or a download prompt.
 */
function sheetView(
  file: WorkspaceFile,
): "image" | "spreadsheet" | "document" | "presentation" | "text" | "tail" | "none" {
  if (workspaceImageType(file.path)) return "image";
  const office = workspaceOfficePreviewType(file.path);
  if (office) return office.kind;
  if (file.too_large) return "tail";
  if (file.binary) return "none";
  return "text";
}

export default function WorkspacePage() {
  const [path, navigateTo] = useQueryState("path", "");
  const [state, dispatch] = React.useReducer(workspacePageReducer, path, (initialPath) => ({
    ...initialWorkspacePageState,
    path: initialPath,
  }));
  // Hide old rows immediately when browser navigation changes the URL.
  const directory = state.path === path ? state.directory : null;
  const entries = directory?.status === "ready" ? directory.entries : [];
  const loading = !directory || directory.status === "loading";
  const refresh = () => dispatch({ type: "refreshDirectory", path });
  const { editor: edit, mkdir } = state;
  const uploadRef = React.useRef<HTMLInputElement>(null);
  const pendingRead = React.useRef<AbortController | null>(null);

  React.useEffect(() => {
    dispatch({ type: "pathChanged", path });
    return () => pendingRead.current?.abort();
  }, [path]);

  React.useEffect(() => {
    if (directory?.status !== "loading") return;
    const controller = new AbortController();
    const { signal } = controller;
    api
      .workspaceList(path, signal)
      .then(({ entries }) => {
        if (!signal.aborted) dispatch({ type: "directoryLoaded", request: directory, entries });
      })
      .catch((err) => {
        if (!signal.aborted) dispatch({ type: "directoryFailed", request: directory, error: (err as Error).message });
      });
    return () => controller.abort();
  }, [directory, path]);

  const hasPendingChanges = Boolean(edit?.dirty || edit?.saving);
  React.useEffect(() => {
    if (!hasPendingChanges) return;
    const warn = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      event.returnValue = true;
    };
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [hasPendingChanges]);

  const crumbs = React.useMemo(() => {
    const parts = path ? path.split("/") : [];
    const acc: { name: string; path: string }[] = [{ name: t("Workspace"), path: "" }];
    let cur = "";
    for (const part of parts) {
      cur = cur ? `${cur}/${part}` : part;
      acc.push({ name: part, path: cur });
    }
    return acc;
  }, [path]);

  const openFile = (e: WorkspaceEntry) => {
    pendingRead.current?.abort();
    // An image skips /workspace/read, which would read up to 2 MiB only to report it as binary.
    if (workspaceImageType(e.path) || workspaceOfficePreviewType(e.path)) {
      dispatch({ type: "fileOpened", file: { path: e.path, size: e.size, binary: true } });
      return;
    }
    const controller = new AbortController();
    pendingRead.current = controller;
    api
      .workspaceRead(e.path, controller.signal)
      .then((file) => {
        if (!controller.signal.aborted) dispatch({ type: "fileOpened", file });
      })
      .catch((err) => {
        if (!controller.signal.aborted)
          toast.error(t("Failed to open file: {error}", { error: (err as Error).message }));
      });
  };

  const closeEditor = () => {
    if (edit?.saving) {
      toast.info(t("Saving…"));
      return;
    }
    if (hasPendingChanges && !window.confirm(t("Discard unsaved changes?"))) return;
    dispatch({ type: "editorClosed" });
  };

  const saveFile = () => {
    if (!edit?.dirty || edit.saving) return;
    const snapshot = { content: edit.content };
    dispatch({ type: "saveStarted", snapshot });
    api
      .workspaceWrite(edit.file.path, snapshot.content)
      .then(() => {
        dispatch({ type: "saveSucceeded", snapshot });
        refresh();
      })
      .catch((err) => {
        toast.error(t("Save failed: {error}", { error: (err as Error).message }));
        dispatch({ type: "saveFailed", snapshot });
      });
  };

  const del = (e: WorkspaceEntry) => {
    const question = e.dir
      ? t('Confirm deleting directory "{name}"? (including everything inside)', { name: e.name })
      : t('Confirm deleting file "{name}"?', { name: e.name });
    if (!window.confirm(question)) return;
    api
      .workspaceDelete(e.path)
      .then(() => {
        toast.success(t("Deleted"));
        refresh();
      })
      .catch((err) => toast.error(t("Delete failed: {error}", { error: (err as Error).message })));
  };

  const doUpload = (files: FileList | null) => {
    if (!files || files.length === 0) return;
    let completedCount = 0;
    api
      .workspaceUpload(path, Array.from(files), {
        onProgress: (p) => {
          completedCount = p.files.filter((f) => f.status === "completed").length;
        },
      })
      .then((r) => {
        toast.success(t("Uploaded {count} files", { count: r.uploaded }));
      })
      .catch((err) => {
        const error = (err as Error).message;
        if (completedCount > 0) {
          toast.error(
            `${t("Uploaded {count} files", { count: completedCount })} — ${t("Upload failed: {error}", { error })}`,
          );
        } else {
          toast.error(t("Upload failed: {error}", { error }));
        }
      })
      .finally(() => {
        if (uploadRef.current) uploadRef.current.value = "";
        refresh();
      });
  };

  const doMkdir = () => {
    const name = mkdir.name.trim();
    if (!name) return;
    const target = path ? `${path}/${name}` : name;
    api
      .workspaceMkdir(target)
      .then(() => {
        toast.success(t("Directory created"));
        dispatch({ type: "directoryCreated", mkdir });
        refresh();
      })
      .catch((err) => toast.error(t("Create failed: {error}", { error: (err as Error).message })));
  };

  const [selectedPaths, setSelectedPaths] = React.useState<Set<string>>(() => new Set());
  const [transferOpen, setTransferOpen] = React.useState(false);
  const [deleteOpen, setDeleteOpen] = React.useState(false);
  const [bulkBusy, setBulkBusy] = React.useState(false);

  // A selection never carries over into another directory.
  // biome-ignore lint/correctness/useExhaustiveDependencies: path is the trigger.
  React.useEffect(() => setSelectedPaths(new Set()), [path]);

  const selectedEntries = React.useMemo(
    () => entries.filter((e) => selectedPaths.has(e.path)),
    [entries, selectedPaths],
  );
  const allSelected = entries.length > 0 && entries.every((e) => selectedPaths.has(e.path));
  const someSelected = !allSelected && entries.some((e) => selectedPaths.has(e.path));

  const toggleSelect = React.useCallback((entryPath: string) => {
    setSelectedPaths((prev) => {
      const next = new Set(prev);
      if (next.has(entryPath)) next.delete(entryPath);
      else next.add(entryPath);
      return next;
    });
  }, []);

  const toggleSelectAll = React.useCallback(() => {
    setSelectedPaths((prev) => {
      if (entries.length > 0 && entries.every((e) => prev.has(e.path))) {
        return new Set();
      }
      return new Set(entries.map((e) => e.path));
    });
  }, [entries]);

  const handleBulkTransfer = React.useCallback(
    async (destPrefix: string) => {
      if (selectedEntries.length === 0) return;
      setBulkBusy(true);
      try {
        const res = await api.s3TransferToS3(
          selectedEntries.map((e) => e.path),
          destPrefix,
        );
        if (res.errors && res.errors.length > 0) {
          toast.warning(
            t("Transferred {count} file(s) ({size}) with {errors} error(s).", {
              count: res.files_transferred,
              size: formatBytes(res.bytes_transferred),
              errors: res.errors.length,
            }),
          );
        } else {
          toast.success(
            t("Uploaded {count} file(s) ({size}) to S3 Storage.", {
              count: res.files_transferred,
              size: formatBytes(res.bytes_transferred),
            }),
          );
        }
        setSelectedPaths(new Set());
        setTransferOpen(false);
      } catch (err) {
        toast.error(t("Transfer failed: {error}", { error: (err as Error).message }));
      } finally {
        setBulkBusy(false);
      }
    },
    [selectedEntries],
  );

  const handleBulkDownload = React.useCallback(async () => {
    const files = selectedEntries.filter((e) => !e.dir);
    if (files.length === 0) return;
    setBulkBusy(true);
    try {
      for (const f of files) {
        await api.workspaceDownload(f.path);
      }
    } catch (err) {
      toast.error(t("Download failed: {error}", { error: (err as Error).message }));
    } finally {
      setBulkBusy(false);
    }
  }, [selectedEntries]);

  const handleBulkDownloadZip = React.useCallback(async () => {
    if (selectedEntries.length === 0) return;
    setBulkBusy(true);
    try {
      await api.workspaceDownloadZip(selectedEntries.map((e) => e.path));
    } catch (err) {
      toast.error(t("Download failed: {error}", { error: (err as Error).message }));
    } finally {
      setBulkBusy(false);
    }
  }, [selectedEntries]);

  const handleBulkDelete = React.useCallback(async () => {
    if (selectedEntries.length === 0) return;
    setBulkBusy(true);
    let deleted = 0;
    let failed = 0;
    try {
      for (const e of selectedEntries) {
        try {
          await api.workspaceDelete(e.path);
          deleted++;
        } catch {
          failed++;
        }
      }
      if (failed > 0) {
        toast.warning(t("Deleted {deleted} item(s), {failed} failed.", { deleted, failed }));
      } else {
        toast.success(t("Deleted {count} item(s).", { count: deleted }));
      }
      setSelectedPaths(new Set());
      setDeleteOpen(false);
      dispatch({ type: "refreshDirectory", path });
    } finally {
      setBulkBusy(false);
    }
  }, [selectedEntries, path]);

  const view = edit && sheetView(edit.file);
  const syncStatus = edit?.dirty ? t("Unsaved changes") : t("In sync");

  return (
    <div className="flex flex-col gap-4">
      {/* Header: breadcrumb + actions */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 items-center gap-1 text-sm">
          <HardDriveIcon className="text-muted-foreground me-1 size-4 shrink-0" />
          {crumbs.map((c, i) => (
            <React.Fragment key={c.path}>
              {i > 0 && <span className="text-muted-foreground">/</span>}
              <button
                type="button"
                onClick={() => navigateTo(c.path)}
                className={cn(
                  "max-w-[160px] truncate rounded px-1.5 py-0.5 hover:bg-accent",
                  i === crumbs.length - 1 ? "text-foreground font-medium" : "text-muted-foreground",
                )}
              >
                {c.name}
              </button>
            </React.Fragment>
          ))}
        </div>
        <div className="flex items-center gap-2">
          <Button variant="outline" size="sm" onClick={() => dispatch({ type: "mkdirOpenChanged", open: true })}>
            <FolderPlusIcon /> {t("New folder")}
          </Button>
          <Button variant="outline" size="sm" onClick={() => uploadRef.current?.click()}>
            <UploadIcon /> {t("Upload")}
          </Button>
          <Button variant="ghost" size="icon" className="size-8" onClick={refresh} title={t("Refresh")}>
            <RefreshCwIcon className={cn("size-4", loading && "animate-spin")} />
          </Button>
          <input ref={uploadRef} type="file" multiple className="hidden" onChange={(e) => doUpload(e.target.files)} />
        </div>
      </div>

      <StorageBulkBar
        mode="workspace"
        selectedEntries={selectedEntries}
        busy={bulkBusy}
        onClear={() => setSelectedPaths(new Set())}
        onTransfer={() => setTransferOpen(true)}
        onDownload={() => void handleBulkDownload()}
        onDownloadZip={() => void handleBulkDownloadZip()}
        onDelete={() => setDeleteOpen(true)}
      />

      <Card>
        <CardContent className="p-0">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-10">
                  <Checkbox
                    checked={allSelected ? true : someSelected ? "indeterminate" : false}
                    onCheckedChange={toggleSelectAll}
                    aria-label={t("Select all")}
                  />
                </TableHead>
                <TableHead>{t("Name")}</TableHead>
                <TableHead className="w-28 text-end">{t("Size")}</TableHead>
                <TableHead className="w-40">{t("Modified")}</TableHead>
                <TableHead className="w-24 text-end">{t("Actions")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {directory?.status === "failed" ? (
                <TableRow>
                  <TableCell colSpan={5} className="py-10 text-center text-sm">
                    <p role="alert">{t("Failed to read directory: {error}", { error: directory.error })}</p>
                    <Button className="mt-2" size="sm" variant="outline" onClick={refresh}>
                      {t("Retry")}
                    </Button>
                  </TableCell>
                </TableRow>
              ) : (
                entries.length === 0 && (
                  <TableRow>
                    <TableCell colSpan={4} className="text-muted-foreground py-10 text-center text-sm">
                      {loading ? t("Loading…") : t("Empty directory")}
                    </TableCell>
                  </TableRow>
                )
              )}
              {entries.map((e) => {
                const isSelected = selectedPaths.has(e.path);
                return (
                  <TableRow key={e.path} className={cn(isSelected && "bg-primary/5")}>
                    <TableCell className="w-10">
                      <Checkbox checked={isSelected} onCheckedChange={() => toggleSelect(e.path)} aria-label={e.name} />
                    </TableCell>
                    <TableCell>
                      <button
                        type="button"
                        onClick={() => (e.dir ? navigateTo(e.path) : openFile(e))}
                        className="flex items-center gap-2 text-start hover:underline"
                      >
                        {e.dir ? (
                          <FolderIcon className="size-4 shrink-0 text-blue-500" />
                        ) : (
                          <FileIcon className="text-muted-foreground size-4 shrink-0" />
                        )}
                        <span className="truncate font-mono text-sm">{e.name}</span>
                      </button>
                    </TableCell>
                    <TableCell className="text-muted-foreground text-end font-mono text-xs">
                      {e.dir ? "—" : formatBytes(e.size)}
                    </TableCell>
                    <TableCell className="text-muted-foreground text-xs">
                      {formatShortDateTime(e.mtime, { year: true, seconds: false })}
                    </TableCell>
                    <TableCell>
                      <div className="flex items-center justify-end gap-1">
                        {!e.dir && (
                          <Button
                            variant="ghost"
                            size="icon"
                            className="size-7"
                            title={t("Download")}
                            onClick={() => downloadFile(e.path)}
                          >
                            <DownloadIcon className="size-3.5" />
                          </Button>
                        )}
                        <Button
                          variant="ghost"
                          size="icon"
                          className="text-destructive size-7"
                          title={t("Delete")}
                          onClick={() => del(e)}
                        >
                          <Trash2Icon className="size-3.5" />
                        </Button>
                      </div>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </CardContent>
      </Card>

      {/* File view / edit */}
      <Sheet open={edit !== null} onOpenChange={(open) => !open && closeEditor()}>
        <SheetContent side="right" className="flex w-full flex-col gap-0 p-0 data-[side=right]:sm:max-w-2xl">
          {edit && (
            <>
              <SheetHeader className="border-b p-4">
                <SheetTitle className="flex items-center gap-2 truncate font-mono text-sm">
                  <FileIcon className="size-4 shrink-0" />
                  <span className="truncate" title={edit.file.path}>
                    {edit.file.path}
                  </span>
                </SheetTitle>
                <SheetDescription className="text-xs">{formatBytes(edit.file.size)}</SheetDescription>
              </SheetHeader>

              {view === "image" && (
                <WorkspaceImagePreview
                  key={edit.file.path}
                  path={edit.file.path}
                  size={edit.file.size}
                  type={workspaceImageType(edit.file.path) ?? ""}
                />
              )}
              {view === "spreadsheet" && (
                <WorkspaceSpreadsheetPreview
                  key={edit.file.path}
                  path={edit.file.path}
                  size={edit.file.size}
                  type={workspaceOfficePreviewType(edit.file.path)?.type ?? ""}
                />
              )}
              {view === "document" && (
                <WorkspaceDocumentPreview
                  key={edit.file.path}
                  path={edit.file.path}
                  size={edit.file.size}
                  type={workspaceOfficePreviewType(edit.file.path)?.type ?? ""}
                />
              )}
              {view === "presentation" && (
                <WorkspacePresentationPreview
                  key={edit.file.path}
                  path={edit.file.path}
                  size={edit.file.size}
                  type={workspaceOfficePreviewType(edit.file.path)?.type ?? ""}
                />
              )}
              {view === "tail" && (
                <WorkspaceTailPreview key={edit.file.path} path={edit.file.path} size={edit.file.size} />
              )}
              {view === "none" && (
                <WorkspaceNoPreview
                  path={edit.file.path}
                  message={t("Binary file; online preview/editing is not supported.")}
                />
              )}
              {view === "text" && (
                <>
                  <Tabs
                    value={edit.mode}
                    onValueChange={(mode) => dispatch({ type: "editorModeChanged", mode: mode as WorkspaceEditorMode })}
                    className="min-h-0 flex-1 gap-0"
                  >
                    <div className="border-b px-3 py-2">
                      <TabsList>
                        <TabsTrigger value="preview">
                          <EyeIcon /> {t("Preview")}
                        </TabsTrigger>
                        <TabsTrigger value="edit">
                          <PencilIcon /> {t("Edit")}
                        </TabsTrigger>
                      </TabsList>
                    </div>
                    <TabsContent value="preview" className="flex min-h-0 flex-col">
                      <WorkspaceTextPreview
                        content={edit.content}
                        kind={workspacePreviewKind(edit.file.path)}
                        path={edit.file.path}
                      />
                    </TabsContent>
                    <TabsContent value="edit" className="min-h-0 p-3">
                      <Textarea
                        aria-label={edit.file.path}
                        value={edit.content}
                        onChange={(ev) => dispatch({ type: "editorContentChanged", content: ev.target.value })}
                        spellCheck={false}
                        className="h-full min-h-[50vh] resize-none font-mono text-xs leading-relaxed"
                      />
                    </TabsContent>
                  </Tabs>
                  <SheetFooter className="flex-row items-center justify-between border-t p-3">
                    <span role="status" className="text-muted-foreground text-xs">
                      {edit.saving ? t("Saving…") : syncStatus}
                    </span>
                    <div className="flex gap-2">
                      <Button variant="outline" onClick={() => downloadFile(edit.file.path)}>
                        <DownloadIcon /> {t("Download")}
                      </Button>
                      <Button onClick={saveFile} disabled={!edit.dirty || edit.saving !== null}>
                        <SaveIcon /> {edit.saving ? t("Saving…") : t("Save")}
                      </Button>
                    </div>
                  </SheetFooter>
                </>
              )}
            </>
          )}
        </SheetContent>
      </Sheet>

      <StorageTransferDialog
        open={transferOpen}
        onOpenChange={setTransferOpen}
        mode="workspace"
        selectedEntries={selectedEntries}
        busy={bulkBusy}
        onConfirm={(destPrefix) => void handleBulkTransfer(destPrefix)}
      />

      <StorageBulkDeleteDialog
        open={deleteOpen}
        onOpenChange={setDeleteOpen}
        selectedEntries={selectedEntries}
        busy={bulkBusy}
        onConfirm={() => void handleBulkDelete()}
      />

      {/* New folder */}
      <Dialog open={mkdir.open} onOpenChange={(open) => dispatch({ type: "mkdirOpenChanged", open })}>
        <DialogContent className="sm:max-w-sm" aria-describedby={undefined}>
          <DialogHeader>
            <DialogTitle>{t("New folder")}</DialogTitle>
          </DialogHeader>
          <Input
            autoFocus
            aria-label={t("Folder name")}
            value={mkdir.name}
            onChange={(e) => dispatch({ type: "mkdirNameChanged", name: e.target.value })}
            onKeyDown={(e) => e.key === "Enter" && doMkdir()}
            placeholder={t("Folder name")}
          />
          <DialogFooter>
            <Button variant="outline" onClick={() => dispatch({ type: "mkdirOpenChanged", open: false })}>
              {t("Cancel")}
            </Button>
            <Button onClick={doMkdir} disabled={!mkdir.name.trim()}>
              {t("Create")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
