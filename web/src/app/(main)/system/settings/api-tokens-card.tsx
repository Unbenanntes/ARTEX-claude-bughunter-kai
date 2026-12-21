"use client";

import * as React from "react";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { KeyRoundIcon } from "lucide-react";
import { toast } from "sonner";

import { CopyButton } from "@/components/copy-button";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { t } from "@/i18n";
import { api } from "@/lib/api";
import { formatShortDateTime } from "@/lib/format";
import { refreshQueries } from "@/lib/query/client";
import { queryKeys } from "@/lib/query/keys";
import type { ApiToken, ApiTokenScope } from "@/lib/types";

// Mirrors perm.TokenScopes in server/perm/scope.go.
const scopes: { value: ApiTokenScope; label: string }[] = [
  { value: "read", label: t("read: GET requests only (artex-mcp-server, read tools)") },
  { value: "mcp", label: t("mcp: read, plus create tasks and start finding retests") },
  { value: "traffic:ingest", label: t("traffic:ingest: upload captured traffic only (browser extension)") },
];

// ApiTokensCard creates, lists and revokes scoped API tokens. A new token is
// shown once, in this card, until the page is left or the next one is made.
export function ApiTokensCard() {
  const queryClient = useQueryClient();
  const tokens = useQuery({ queryKey: queryKeys.apiTokens(), queryFn: api.apiTokens });
  const [name, setName] = React.useState("");
  const [scope, setScope] = React.useState<ApiTokenScope>("read");
  const [created, setCreated] = React.useState<{ token: string; row: ApiToken } | null>(null);
  const [revoking, setRevoking] = React.useState<ApiToken | null>(null);

  const refresh = () => refreshQueries(queryClient, { queryKey: queryKeys.apiTokens() });
  const create = useMutation({
    mutationFn: () => api.createApiToken(name.trim(), scope),
    onSuccess: (out) => {
      setCreated({ token: out.token, row: out.api_token });
      setName("");
      void refresh();
    },
    onError: (e) => toast.error(t("Create failed: {error}", { error: e.message })),
  });
  const revoke = useMutation({
    mutationFn: (id: number) => api.revokeApiToken(id),
    onSuccess: (_, id) => {
      if (created?.row.id === id) setCreated(null);
      void refresh();
    },
    onError: (e) => toast.error(t("Delete failed: {error}", { error: e.message })),
  });

  const rows = tokens.data?.tokens ?? [];
  return (
    <Card className="mb-4 break-inside-avoid md:mb-6">
      <CardHeader>
        <CardTitle className="flex items-center gap-2 text-base">
          <KeyRoundIcon className="size-4" />
          {t("API tokens")}
        </CardTitle>
        <CardDescription>
          {t(
            "For clients that should not hold your console session, such as the browser extension and artex-mcp-server. Each token is limited to its scope and sent as Authorization: Bearer. It is shown once; ARTEX keeps only a hash of it.",
          )}
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <form
          className="flex flex-col gap-3"
          onSubmit={(e) => {
            e.preventDefault();
            if (name.trim()) create.mutate();
          }}
        >
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="api-token-name">{t("Name")}</Label>
            <Input
              id="api-token-name"
              value={name}
              maxLength={100}
              onChange={(e) => setName(e.target.value)}
              placeholder={t("e.g. traffic extension on my laptop")}
            />
          </div>
          <div className="flex flex-col gap-1.5">
            <Label htmlFor="api-token-scope">{t("Scope")}</Label>
            <Select value={scope} onValueChange={(v) => setScope(v as ApiTokenScope)}>
              <SelectTrigger id="api-token-scope">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {scopes.map((s) => (
                  <SelectItem key={s.value} value={s.value}>
                    {s.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div>
            <Button type="submit" disabled={!name.trim() || create.isPending}>
              {t("Create")}
            </Button>
          </div>
        </form>

        {created && (
          <div className="flex flex-col gap-2 rounded-md border p-3" role="status">
            <span className="text-sm">
              {t("Copy the token for {name} now; it is not shown again.", { name: created.row.name })}
            </span>
            <code className="break-all rounded bg-muted px-2 py-1 text-xs">{created.token}</code>
            <div className="flex gap-2">
              <CopyButton text={created.token} />
              <Button type="button" size="sm" variant="ghost" onClick={() => setCreated(null)}>
                {t("Done")}
              </Button>
            </div>
          </div>
        )}

        {tokens.isError && (
          <p className="text-destructive text-xs" role="alert">
            {t("Failed to load: {error}", { error: tokens.error.message })}
          </p>
        )}
        {rows.length > 0 && (
          <Table aria-label={t("API tokens")}>
            <TableHeader>
              <TableRow>
                <TableHead>{t("Name")}</TableHead>
                <TableHead>{t("Scope")}</TableHead>
                <TableHead>{t("Created at")}</TableHead>
                <TableHead>{t("Last used")}</TableHead>
                <TableHead className="text-right">{t("Actions")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((row) => (
                <TableRow key={row.id}>
                  <TableCell className="max-w-48 truncate" title={row.username}>
                    {row.name}
                  </TableCell>
                  <TableCell>
                    <code className="text-xs">{row.scope}</code>
                  </TableCell>
                  <TableCell>{formatShortDateTime(row.created_at, { year: true, seconds: false })}</TableCell>
                  <TableCell>
                    {formatShortDateTime(row.last_used_at, { year: true, seconds: false, empty: t("Never") })}
                  </TableCell>
                  <TableCell className="text-right">
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      disabled={revoke.isPending}
                      onClick={() => setRevoking(row)}
                    >
                      {t("Revoke")}
                    </Button>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )}
      </CardContent>

      <AlertDialog open={revoking !== null} onOpenChange={(open) => !open && setRevoking(null)}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("Revoke {name}?", { name: revoking?.name ?? "" })}</AlertDialogTitle>
            <AlertDialogDescription>
              {t("Clients using this token are refused from now on. This cannot be undone.")}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("Cancel")}</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                if (revoking) revoke.mutate(revoking.id);
                setRevoking(null);
              }}
            >
              {t("Revoke")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  );
}
