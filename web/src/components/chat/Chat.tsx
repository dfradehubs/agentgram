"use client";

import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useAgents } from "@/hooks/useAgents";
import { useUser } from "@/hooks/useUser";
import { useSessions } from "@/hooks/useSessions";
import { useChat } from "@/hooks/useChat";
import { useSessionSubscription } from "@/hooks/useSessionSubscription";
import { useMCPContext } from "@/contexts/MCPContext";
import { useConfig } from "@/contexts/ConfigContext";
import { usePreferencesContext } from "@/contexts/PreferencesContext";
import { useAgentContext } from "@/contexts/AgentContext";
import { useT } from "@/lib/i18n";
import { EmptyState } from "./EmptyState";
import { FirstRunWizard } from "./FirstRunWizard";
import { AgentInfoView } from "./AgentInfoView";
import { ChatHeader } from "./ChatHeader";
import { ChatTopBar } from "./ChatTopBar";
import { ChatMessages } from "./ChatMessages";
import { ChatInput } from "./ChatInput";
import { MCPToolsPanel } from "../mcp/MCPToolsPanel";
import { Button } from "@/components/ui/button";
import type { Attachment } from "@/lib/types";
import { resolveMentions, type MentionOption } from "@/lib/mentions";
import { groupRequiresGitHubConnection } from "@/lib/groups";
import { reconnectMCPServer, getSession as fetchSession, shareSession, getMCPOAuth2LoginURL, ApiError } from "@/lib/api";
import { toast } from "sonner";
import {
  AlertTriangle,
  Github,
  KeyRound,
  Loader2,
  RefreshCw,
  Server,
} from "lucide-react";

const chatWidthClass = {
  normal: "max-w-3xl",
  wide: "max-w-5xl",
  full: "max-w-full px-4",
} as const;

const MAX_FILE_SIZE = 10 * 1024 * 1024; // 10MB

// Distance from the bottom (px) within which the viewport is considered "at the
// bottom" and auto-scroll stays pinned.
const NEAR_BOTTOM_THRESHOLD_PX = 120;
// scrollTop below which older messages are loaded (infinite scroll upward).
const LOAD_OLDER_THRESHOLD_PX = 100;

// Recovery polling after a reload while a run may still be in flight server-side.
const RUN_RECOVERY_POLL_MS = 1500;
const RUN_RECOVERY_MAX_POLLS = 40; // ~60s before falling back to a re-send

export function Chat() {
  const { agents, currentAgent, isLoading: agentsLoading } = useAgents();
  const { user, displayName } = useUser();
  const { focusKey } = useAgentContext();
  const { sessions, currentSession, sessionResetKey, refreshSessions, pendingMultiAgentIds, activeGroupId, multiAgentGroups, createNewSession, wantsNewChat, newGroupConversation, markSessionActive, hasMoreMessages, isLoadingMore, loadOlderMessages } = useSessions();
  const {
    currentMCPServer,
    currentMCPSession,
    currentMultiMCPSession,
    selectedMCPServerIds,
    isMCPMulti,
    mcpServers,
    refreshMCPSessions,
    refreshMultiMCPSessions,
    refreshServers,
  } = useMCPContext();
  const config = useConfig();
  const { preferences, updatePreference } = usePreferencesContext();
  const t = useT();
  const messagesEndRef = useRef<HTMLDivElement>(null);
  const scrollContainerRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  // Auto-scroll state: pinnedRef tracks whether we follow the bottom;
  // isProgrammaticScrollRef marks scrolls WE trigger so the scroll listener can
  // tell them apart from the user's own scrolling.
  const pinnedRef = useRef(true);
  const isProgrammaticScrollRef = useRef(false);
  const prevScrollHeightRef = useRef(0);

  // Mode detection
  const isMCP = !!(currentMCPServer || isMCPMulti);
  const activeMCPSession = isMCPMulti ? currentMultiMCPSession : currentMCPSession;

  // Group detection: explicit selection in the sidebar, or the open session's
  // own group binding (e.g. a group session opened from an agent's session list).
  const effectiveGroupId = activeGroupId || currentSession?.group_id || null;

  // Multi-agent detection: prefer group's agentIds, then session, then pending
  const activeGroup = effectiveGroupId ? multiAgentGroups.find(g => g.id === effectiveGroupId) : null;
  const multiAgentIds = useMemo(() => (
    activeGroup && activeGroup.agentIds.length > 0
      ? activeGroup.agentIds
      : currentSession?.is_multi_agent || currentSession?.source === "slack"
        ? (currentSession?.agent_ids || [])
        : pendingMultiAgentIds
  ), [activeGroup, currentSession?.is_multi_agent, currentSession?.source, currentSession?.agent_ids, pendingMultiAgentIds]);
  const isSlackSession = currentSession?.source === "slack";
  // A moderated group is the only multi-agent surface now: the moderator picks
  // who answers (optionally steered by @mentions). Slack multi-agent threads
  // are read-only from the web — respond from Slack.
  const isGroup = !isMCP && !!effectiveGroupId;
  const isMultiAgent = isGroup || (!isMCP && isSlackSession);
  const isReadOnly = isSlackSession && !effectiveGroupId;
  const mentionOptions = useMemo<MentionOption[]>(() => {
    if (!isGroup) return [];
    return multiAgentIds.flatMap((id) => {
      const agent = agents.find((candidate) => candidate.id === id);
      if (!agent) return [];
      return [{
        id,
        label: agent.name || id,
        description: agent.description,
      }];
    });
  }, [agents, isGroup, multiAgentIds]);
  const mentionableAgentIds = useMemo(
    () => mentionOptions.map((option) => option.id),
    [mentionOptions],
  );

  // MCP model selection
  const defaultModel = config.available_models.find((m) => m.default) || config.available_models[0];
  const [selectedModelId, setSelectedModelId] = useState(defaultModel?.id || "");
  useEffect(() => {
    if (defaultModel && !selectedModelId) {
      setSelectedModelId(defaultModel.id);
    }
  }, [defaultModel, selectedModelId]);

  // MCP server IDs
  const mcpServerIds = isMCPMulti
    ? selectedMCPServerIds
    : currentMCPServer
      ? [currentMCPServer.id]
      : [];

  // State
  const [pendingAttachments, setPendingAttachments] = useState<Attachment[]>([]);
  const [copied, setCopied] = useState(false);
  const [copiedMessageIdx, setCopiedMessageIdx] = useState<number | null>(null);
  const [exporting, setExporting] = useState(false);
  const [showToolsPanel, setShowToolsPanel] = useState(false);
  const [isMCPReconnecting, setIsMCPReconnecting] = useState(false);
  const [isSharing, setIsSharing] = useState(false);

  // Determine chat params based on mode
  const chatAgentId = isMCP ? (mcpServerIds[0] || "") : (currentAgent?.id || "");
  const chatAgentName = isMCP ? (currentMCPServer?.name || "") : (currentAgent?.name || "");
  const chatSessionName = isMCP
    ? (activeMCPSession?.session_name || "")
    : (currentSession?.session_name || "");
  const chatSessionId = isMCP ? activeMCPSession?.session_id : currentSession?.session_id;
  const chatInitialMessages = isMCP
    ? (activeMCPSession?.messages || [])
    : (currentSession?.messages || []);

  const onSessionCreated = useCallback((sessionId?: string, sessionName?: string) => {
    if (isMCP) {
      if (isMCPMulti) {
        refreshMultiMCPSessions();
      } else {
        refreshMCPSessions();
      }
    } else {
      if (sessionId) markSessionActive(sessionId, sessionName);
      refreshSessions();
    }
  }, [isMCP, isMCPMulti, refreshMCPSessions, refreshMultiMCPSessions, refreshSessions, markSessionActive]);

  const {
    messages,
    timeline,
    input,
    setInput,
    sendMessage,
    activeStreamAgentIds,
    isLoading,
    error,
    errorType,
    stop,
    retry,
    replaceMessages,
    prependMessages,
    isReconnecting: isChatReconnecting,
    reconnectToRun,
  } = useChat({
    agentId: chatAgentId,
    agentName: chatAgentName,
    sessionName: chatSessionName,
    sessionId: chatSessionId,
    sessionResetKey: isMCP ? 0 : sessionResetKey,
    initialMessages: chatInitialMessages,
    onSessionCreated,
    mcpConfig: isMCP && mcpServerIds.length > 0
      ? { serverIds: mcpServerIds, modelId: selectedModelId }
      : undefined,
    groupId: effectiveGroupId || undefined,
    groupAgentIds: multiAgentIds,
    userName: displayName,
  });

  // Listen for GitHub OAuth popup completion → auto-retry
  useEffect(() => {
    const handler = (e: MessageEvent) => {
      if (e.data?.type === "github_connected") {
        retry();
      }
    };
    window.addEventListener("message", handler);
    return () => window.removeEventListener("message", handler);
  }, [retry]);

  // Real-time subscription for group sessions: reload messages + sessions on RUN_FINISHED
  useSessionSubscription({
    sessionId: chatSessionId,
    groupId: effectiveGroupId || undefined,
    enabled: !!effectiveGroupId && !!chatSessionId && !isLoading,
    onEvent: useCallback((event: Record<string, unknown>) => {
      if (event.type === "RUN_FINISHED") {
        refreshSessions();
        // Reload messages from server so other users' messages appear immediately
        if (chatSessionId && currentAgent?.id) {
          fetchSession(currentAgent.id, chatSessionId)
            .then((session) => {
              if (session.messages) {
                replaceMessages(session.messages);
              }
            })
            .catch(() => {});
        }
      }
    }, [refreshSessions, chatSessionId, currentAgent?.id, replaceMessages]),
  });

  // Auto-scroll (pin-to-bottom). We follow the bottom while pinned. The user
  // unpins by scrolling up and re-pins by returning to the bottom on their own.
  // The key to not trapping the viewport during streaming is distinguishing OUR
  // programmatic scroll from the user's: isProgrammaticScrollRef is set right
  // before we scroll and cleared on the next frame, so the `scroll` event our
  // own scrollTop change produces is ignored by handleScroll.
  const scrollToBottom = useCallback(() => {
    const container = scrollContainerRef.current;
    if (!container) return;
    isProgrammaticScrollRef.current = true;
    // Direct scrollTop (not scrollIntoView) is synchronous, predictable, and
    // never scrolls ancestor containers.
    container.scrollTop = container.scrollHeight;
    requestAnimationFrame(() => {
      isProgrammaticScrollRef.current = false;
    });
  }, []);

  // Handle loading older messages when scrolling near the top
  const handleLoadOlder = useCallback(async () => {
    if (!hasMoreMessages || isLoadingMore) return;
    const container = scrollContainerRef.current;
    if (container) {
      prevScrollHeightRef.current = container.scrollHeight;
    }
    const olderMessages = await loadOlderMessages();
    if (olderMessages.length > 0) {
      prependMessages(olderMessages);
    }
  }, [hasMoreMessages, isLoadingMore, loadOlderMessages, prependMessages]);
  // Read the latest handleLoadOlder from the scroll listener without re-attaching.
  const handleLoadOlderRef = useRef(handleLoadOlder);
  handleLoadOlderRef.current = handleLoadOlder;

  // Callback ref for the scrollable messages container. Attaching the scroll
  // listeners here (instead of a mount-time effect) is essential: the container
  // is rendered conditionally (EmptyState shows first, and after a reload the
  // session restores async), so a `useEffect(() => ..., [])` would capture a
  // null container and never re-run — leaving no listeners, so the user's scroll
  // never unpins and streaming keeps yanking the view to the bottom.
  const scrollCleanupRef = useRef<(() => void) | null>(null);
  const attachScrollContainer = useCallback((node: HTMLDivElement | null) => {
    if (scrollCleanupRef.current) {
      scrollCleanupRef.current();
      scrollCleanupRef.current = null;
    }
    scrollContainerRef.current = node;
    if (!node) return;

    const isNearBottom = () =>
      node.scrollHeight - node.scrollTop - node.clientHeight < NEAR_BOTTOM_THRESHOLD_PX;

    // Immediate, defensive unpin signal: produced only by the user.
    const handleWheel = (event: WheelEvent) => {
      if (event.deltaY < 0) pinnedRef.current = false;
    };
    // Touch drag downward moves content down = scrolling up; unpin.
    let lastTouchY = 0;
    const handleTouchStart = (event: TouchEvent) => {
      lastTouchY = event.touches[0]?.clientY ?? 0;
    };
    const handleTouchMove = (event: TouchEvent) => {
      const y = event.touches[0]?.clientY ?? 0;
      if (y > lastTouchY) pinnedRef.current = false;
      lastTouchY = y;
    };
    // Only the USER's scroll updates the pinned state; our own programmatic
    // scroll is ignored so it can't re-pin the view the user just left. Also
    // triggers load-more near the top.
    const handleScroll = () => {
      if (isProgrammaticScrollRef.current) return;
      pinnedRef.current = isNearBottom();
      if (node.scrollTop < LOAD_OLDER_THRESHOLD_PX) handleLoadOlderRef.current();
    };

    node.addEventListener("wheel", handleWheel, { passive: true });
    node.addEventListener("touchstart", handleTouchStart, { passive: true });
    node.addEventListener("touchmove", handleTouchMove, { passive: true });
    node.addEventListener("scroll", handleScroll, { passive: true });
    scrollCleanupRef.current = () => {
      node.removeEventListener("wheel", handleWheel);
      node.removeEventListener("touchstart", handleTouchStart);
      node.removeEventListener("touchmove", handleTouchMove);
      node.removeEventListener("scroll", handleScroll);
    };
  }, []);

  // Follow the bottom on every streaming delta / timeline change while pinned.
  // This also fires on initial session load (the hook calls setTimeline), so a
  // freshly opened session starts pinned at the bottom.
  useEffect(() => {
    if (!pinnedRef.current) return;
    scrollToBottom();
  }, [timeline, scrollToBottom]);

  // Preserve scroll position after older messages are prepended. The scrollTop
  // adjustment is marked programmatic so it doesn't disturb pinnedRef.
  useEffect(() => {
    const container = scrollContainerRef.current;
    if (!container || prevScrollHeightRef.current === 0) return;
    const heightDiff = container.scrollHeight - prevScrollHeightRef.current;
    if (heightDiff > 0) {
      isProgrammaticScrollRef.current = true;
      container.scrollTop += heightDiff;
      requestAnimationFrame(() => {
        isProgrammaticScrollRef.current = false;
      });
    }
    prevScrollHeightRef.current = 0;
  }, [messages]);

  // Every session/agent change starts pinned at the bottom; the hook's
  // setTimeline on load then triggers scrollToBottom via the effect above.
  useEffect(() => {
    pinnedRef.current = true;
  }, [chatSessionId, sessionResetKey]);

  // Recover an in-flight run after a page reload. When the last persisted
  // message is from the user, a run may still be running on the server (the
  // backend keeps it alive after the client disconnects). First try to RECONNECT
  // to the live stream (replay of what was written + new tokens). If there is no
  // active run to reconnect to (204), fall back to polling the session for the
  // persisted reply, and only re-send as a last resort if nothing arrives. MCP
  // sessions use a different path and keep the old retry behaviour.
  //
  // Cancellation is keyed off the session (a separate effect below), NOT off
  // isLoading — so the reconnect (which itself toggles isLoading) is not aborted
  // by the recovery effect re-running. The gate ref ensures recovery starts at
  // most once per session load.
  // Recovery/reconnect requests are agent-scoped; in group mode the sidebar's
  // currentAgent may be unrelated (or inaccessible) — prefer a roster agent.
  const agentIdForRecovery = (effectiveGroupId && multiAgentIds[0]) || currentAgent?.id;
  const recoveryRef = useRef<{ sessionId: string | null; cancel: () => void }>({
    sessionId: null,
    cancel: () => {},
  });
  useEffect(() => {
    const ref = recoveryRef.current;
    return () => {
      ref.cancel();
      recoveryRef.current = { sessionId: null, cancel: () => {} };
    };
  }, [chatSessionId]);
  useEffect(() => {
    if (!chatSessionId || isLoading || isChatReconnecting || isMCP) return;
    // The run failed in front of the user: the error banner offers Retry, so
    // there is nothing to recover (and re-sending on our own would be wrong).
    if (error) return;
    if (!agentIdForRecovery) return;
    if (recoveryRef.current.sessionId === chatSessionId) return; // already handled
    // Read `messages` directly (it's a dependency) so this re-evaluates once the
    // session's messages finish loading after a reload — at first run they may
    // still be empty, and the recovery must not be missed.
    const lastMsg = messages[messages.length - 1];
    if (!lastMsg || lastMsg.role !== "user") return;

    let cancelled = false;
    let timer: ReturnType<typeof setTimeout>;
    recoveryRef.current = {
      sessionId: chatSessionId,
      cancel: () => {
        cancelled = true;
        clearTimeout(timer);
      },
    };

    const startPolling = () => {
      let polls = 0;
      const poll = async () => {
        polls += 1;
        try {
          const session = await fetchSession(agentIdForRecovery, chatSessionId);
          if (cancelled) return;
          const serverMessages = session.messages ?? [];
          const last = serverMessages[serverMessages.length - 1];
          if (last && last.role === "assistant") {
            replaceMessages(serverMessages); // run finished server-side
            return;
          }
        } catch {
          // ignore and keep polling
        }
        if (cancelled) return;
        if (polls >= RUN_RECOVERY_MAX_POLLS) {
          retry(lastMsg); // fallback: the run was genuinely lost
          return;
        }
        timer = setTimeout(poll, RUN_RECOVERY_POLL_MS);
      };
      timer = setTimeout(poll, RUN_RECOVERY_POLL_MS);
    };

    // Try live reconnect first; fall back to polling if there's no active run.
    (async () => {
      const reconnected = await reconnectToRun(agentIdForRecovery, chatSessionId);
      if (cancelled || reconnected) return;
      startPolling();
    })();
    // No cleanup here — cancellation is handled by the [chatSessionId] effect.
  }, [chatSessionId, messages, isLoading, isChatReconnecting, isMCP, error, agentIdForRecovery, replaceMessages, retry, reconnectToRun]);

  // Focus input on agent/session change
  useEffect(() => {
    const timer = setTimeout(() => inputRef.current?.focus({ preventScroll: true }), 50);
    return () => clearTimeout(timer);
  }, [currentAgent, currentSession, focusKey, currentMCPServer, selectedMCPServerIds]);

  // Helpers
  const getAgentName = useCallback((agentId: string) => {
    const agent = agents.find((a) => a.id === agentId);
    return agent?.name || agentId;
  }, [agents]);

  const entityName = isMCPMulti
    ? "Multi-MCP"
    : currentMCPServer?.name || currentAgent?.name || t("common.agent");

  const copyConversation = useCallback(() => {
    if (messages.length === 0) return;
    const text = messages
      .filter((m) => m.role !== "system")
      .map((m) => {
        const name = m.role === "user"
          ? t("common.user")
          : entityName;
        return `${name}: ${m.content}`;
      })
      .join("\n\n");
    navigator.clipboard.writeText(text).then(() => {
      setCopied(true);
      setTimeout(() => setCopied(false), 2000);
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [messages, entityName]);

  const handleExportPDF = useCallback(async () => {
    if (messages.length === 0 || !scrollContainerRef.current) return;
    setExporting(true);
    try {
      const { exportChatToPDF } = await import("@/lib/export-pdf");
      const sessionName = isMCP
        ? activeMCPSession?.session_name
        : currentSession?.session_name;
      await exportChatToPDF(
        scrollContainerRef.current,
        entityName,
        sessionName,
      );
    } catch (err) {
      console.error("PDF export failed:", err);
    } finally {
      setExporting(false);
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [messages, entityName, currentSession, activeMCPSession, isMCP]);

  const copyMessage = useCallback((idx: number, text: string) => {
    navigator.clipboard.writeText(text).then(() => {
      setCopiedMessageIdx(idx);
      setTimeout(() => setCopiedMessageIdx(null), 2000);
    });
  }, []);

  const handleSend = useCallback(() => {
    // A fresh send always snaps back to the bottom and follows the response.
    pinnedRef.current = true;
    scrollToBottom();
    const atts = pendingAttachments.length > 0 ? pendingAttachments : undefined;
    if (isGroup) {
      // Moderated group debate. Any @<agent-id> mentions matching the roster
      // steer the moderator (roster override); otherwise it picks freely.
      // Tolerant match: case-insensitive, ignores trailing punctuation.
      const mentionResolution = resolveMentions(input, mentionableAgentIds);
      if (mentionResolution.error) {
        toast.error(mentionResolution.error === "ambiguous"
          ? "That @mention matches more than one agent. Use a unique agent ID."
          : "One or more @mentions do not match an agent in this group.");
        return;
      }
      sendMessage(undefined, undefined, atts, undefined, undefined, {
        agentIds: mentionResolution.agentIds.length > 0 ? mentionResolution.agentIds : undefined,
      });
    } else {
      sendMessage(undefined, undefined, atts);
    }
    setPendingAttachments([]);
    if (inputRef.current) {
      inputRef.current.style.height = "auto";
    }
  }, [pendingAttachments, isGroup, input, mentionableAgentIds, sendMessage, scrollToBottom]);

  const handleFileSelect = useCallback((files: FileList | null) => {
    if (!files) return;
    Array.from(files).forEach((file) => {
      if (file.size > MAX_FILE_SIZE) return;
      const reader = new FileReader();
      reader.onload = () => {
        const result = reader.result as string;
        const base64 = result.split(",")[1];
        setPendingAttachments((prev) => [
          ...prev,
          {
            filename: file.name,
            content_type: file.type || "application/octet-stream",
            data: base64,
          },
        ]);
      };
      reader.readAsDataURL(file);
    });
  }, []);

  const handleRemoveAttachment = useCallback((i: number) => {
    setPendingAttachments((prev) => prev.filter((_, idx) => idx !== i));
  }, []);

  const handleReconnect = async () => {
    if (!currentMCPServer) return;
    setIsMCPReconnecting(true);
    try {
      await reconnectMCPServer(currentMCPServer.id);
      await refreshServers();
      toast.success(t("mcp.reconnected", { name: currentMCPServer.name }));
    } catch (err: unknown) {
      const apiErr = err as { status?: number; message?: string };
      if (apiErr.status === 403 && apiErr.message === "oauth2_consent_required") {
        window.open(
          getMCPOAuth2LoginURL(currentMCPServer.id, window.location.href),
          "_blank",
          "width=600,height=700"
        );
        const handler = (e: MessageEvent) => {
          if (e.data?.type === "mcp-oauth-complete") {
            window.removeEventListener("message", handler);
            handleReconnect();
          }
        };
        window.addEventListener("message", handler);
      } else {
        toast.error(t("mcp.reconnectError"));
      }
    } finally {
      setIsMCPReconnecting(false);
    }
  };

  const handleShare = useCallback(async () => {
    if (!currentAgent || !chatSessionId || isMCP) return;
    setIsSharing(true);
    try {
      const resp = await shareSession(currentAgent.id, chatSessionId);
      const url = `${window.location.origin}/shared/${resp.token}`;
      await navigator.clipboard.writeText(url);
      toast.success(t("sessions.shareSuccess"));
    } catch {
      toast.error(t("sessions.shareError"));
    } finally {
      setIsSharing(false);
    }
  }, [currentAgent, chatSessionId, isMCP, t]);

  // Callbacks for "New conversation" from the info view — sets wantsNewChat to bypass info view
  // Must be declared before any early returns to maintain consistent hook order
  const handleNewAgentConversation = useCallback(() => {
    createNewSession(); // sets wantsNewChat=true, clears session
  }, [createNewSession]);

  const handleNewGroupConversation = useCallback(() => {
    if (!activeGroupId) return;
    newGroupConversation(); // fresh chat, keeps the group context
  }, [newGroupConversation, activeGroupId]);

  // Empty state: no agent and not in MCP mode
  const framed = (node: React.ReactNode, title?: string, kind?: string) => (
    <div className="flex min-h-0 flex-1 flex-col">
      <ChatTopBar title={title} kind={kind} />
      <div className="flex min-h-0 flex-1 flex-col overflow-y-auto">{node}</div>
    </div>
  );

  if (!isMCP && !currentAgent) {
    if (!agentsLoading && agents.length === 0) {
      return framed(<FirstRunWizard />);
    }
    return framed(<EmptyState />);
  }

  // MCP empty state: no servers selected
  if (isMCP && mcpServerIds.length === 0) {
    return framed(
      <div className="flex flex-1 items-center justify-center">
        <div className="text-center">
          <Server className="mx-auto mb-4 h-12 w-12 text-muted-foreground/30" />
          <p className="text-sm text-muted-foreground">{t("mcp.selectServer")}</p>
        </div>
      </div>,
      undefined,
      "MCP",
    );
  }

  // Info view: show agent/group/MCP details when no active session (unless user clicked "New conversation")
  if (!wantsNewChat) {
    if (currentAgent && !currentSession && !isMCP && !activeGroupId) {
      return framed(<AgentInfoView mode="agent" agent={currentAgent} sessions={sessions} onNewConversation={handleNewAgentConversation} />, currentAgent.name, t("palette.group.agents"));
    }
    if (activeGroupId && !currentSession && !isMCP) {
      return framed(<AgentInfoView mode="group" group={activeGroup} sessions={sessions} onNewConversation={handleNewGroupConversation} />, activeGroup?.name, t("palette.group.groups"));
    }
    if (isMCP && !activeMCPSession && !isMCPMulti && currentMCPServer) {
      return framed(<AgentInfoView mode="mcp" mcpServer={currentMCPServer} sessions={[]} onNewConversation={handleNewAgentConversation} />, currentMCPServer.name, "MCP");
    }
  }

  const githubRequired = !isMCP && !user?.githubConnected && (effectiveGroupId
    ? groupRequiresGitHubConnection(activeGroup?.agentIds ?? [], agents, false)
    : !!currentAgent?.require_github_token);
  const widthCls = chatWidthClass[preferences.chatWidth] || chatWidthClass.wide;

  const isInputDisabled = isMCP
    ? (isMCPMulti
      ? !selectedMCPServerIds.some((id) => mcpServers.find((s) => s.id === id)?.status === "connected")
      : currentMCPServer?.status !== "connected")
    : (!!githubRequired || isReadOnly); // Slack threads are read-only from the web

  // Multi-MCP display info
  const multiServers = isMCPMulti
    ? selectedMCPServerIds.map((id) => mcpServers.find((s) => s.id === id)).filter(Boolean)
    : [];

  const multiMCPServerNames = multiServers.map((s) => s!.name);

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <ChatHeader
        isMCP={isMCP}
        isMCPMulti={isMCPMulti}
        isMultiAgent={isMultiAgent}
        currentAgent={currentAgent}
        currentSessionName={currentSession?.session_name}
        multiAgentIds={multiAgentIds}
        activeGroupId={activeGroupId}
        multiAgentGroups={multiAgentGroups}
        getAgentName={getAgentName}
        currentMCPServer={currentMCPServer}
        multiServers={multiServers}
        selectedModelId={selectedModelId}
        onModelChange={setSelectedModelId}
        availableModels={config.available_models}
        onShowToolsPanel={() => setShowToolsPanel(true)}
        showThinking={preferences.showThinking}
        onToggleThinking={() => updatePreference("showThinking", !preferences.showThinking)}
        hasMessages={messages.length > 0}
        onExportPDF={handleExportPDF}
        exporting={exporting}
        onCopyConversation={copyConversation}
        copied={copied}
        onShare={!isMCP && currentAgent && chatSessionId ? handleShare : undefined}
        sharing={isSharing}
      />

      {/* GitHub connection required banner (agent mode only) */}
      {githubRequired && (
        <div role="alert" className="flex items-center gap-3 border-b border-yellow-300/30 bg-yellow-50 dark:bg-yellow-950/20 px-6 py-2.5">
          <AlertTriangle className="h-4 w-4 shrink-0 text-yellow-600" />
          <p className="text-sm text-yellow-800 dark:text-yellow-200">
            {t("chat.githubRequired")}
          </p>
          <Button
            variant="outline"
            size="sm"
            onClick={() => window.location.href = "/auth/github/login"}
            className="h-7 shrink-0 gap-1.5 border-yellow-400 text-xs text-yellow-800 hover:bg-yellow-100 dark:border-yellow-600 dark:text-yellow-200"
          >
            <Github className="h-3 w-3" />
            {t("chat.connectGithub")}
          </Button>
        </div>
      )}

      {/* MCP connection error banner */}
      {isMCP && !isMCPMulti && currentMCPServer?.status === "error" && (
        <div role="alert" className="flex items-center gap-2 border-b border-destructive/20 bg-destructive/5 px-6 py-2">
          <p className="flex-1 text-xs text-destructive">
            {t("mcp.connectionError", { error: currentMCPServer.status_error || "" })}
          </p>
          <Button
            variant="outline"
            size="sm"
            onClick={handleReconnect}
            disabled={isMCPReconnecting}
            className="h-7 text-xs"
          >
            {isMCPReconnecting ? (
              <Loader2 className="mr-1 h-3 w-3 animate-spin" />
            ) : (
              <RefreshCw className="mr-1 h-3 w-3" />
            )}
            {t("common.retry")}
          </Button>
        </div>
      )}

      {/* MCP OAuth2 connect banner */}
      {isMCP && !isMCPMulti && currentMCPServer?.auth_type === "oauth2" && !currentMCPServer?.oauth2_connected && (
        <div role="alert" className="flex items-center gap-2 border-b border-amber-500/20 bg-amber-500/5 px-6 py-2">
          <p className="flex-1 text-xs text-amber-700 dark:text-amber-400">
            This server requires OAuth2 authorization to connect
          </p>
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              window.open(
                getMCPOAuth2LoginURL(currentMCPServer.id, window.location.href),
                "_blank",
                "width=600,height=700"
              );
              const handler = (e: MessageEvent) => {
                if (e.data?.type === "mcp-oauth-complete") {
                  window.removeEventListener("message", handler);
                  refreshServers();
                }
              };
              window.addEventListener("message", handler);
            }}
            className="h-7 shrink-0 gap-1.5 text-xs"
          >
            <KeyRound className="h-3 w-3" />
            Conectar
          </Button>
        </div>
      )}

      {/* Messages area */}
      <ChatMessages
        isMCP={isMCP}
        isMCPMulti={isMCPMulti}
        isMultiAgent={isMultiAgent}
        showThinking={preferences.showThinking}
        sessionId={chatSessionId}
        agentId={chatAgentId}
        timeline={timeline}
        messages={messages}
        isLoading={isLoading}
        activeStreamAgentIds={activeStreamAgentIds}
        currentAgent={currentAgent}
        currentMCPServer={currentMCPServer}
        mcpServers={mcpServers}
        multiMCPServerNames={multiMCPServerNames}
        selectedModelId={selectedModelId}
        getAgentName={getAgentName}
        user={user}
        currentUserName={displayName}
        copiedMessageIdx={copiedMessageIdx}
        onCopyMessage={copyMessage}
        onRetry={retry}
        widthCls={widthCls}
        scrollContainerRef={attachScrollContainer}
        messagesEndRef={messagesEndRef}
        hasMoreMessages={hasMoreMessages}
        isLoadingMore={isLoadingMore}
        onLoadOlder={handleLoadOlder}
      />

      {/* Reconnecting banner */}
      {isChatReconnecting && (
        <div role="status" aria-live="polite" className="flex items-center justify-center gap-2 border-t border-yellow-300/30 bg-yellow-50 dark:bg-yellow-950/20 px-6 py-2">
          <Loader2 className="h-3 w-3 animate-spin text-yellow-600 dark:text-yellow-400" />
          <p className="text-xs text-yellow-800 dark:text-yellow-200">{t("chat.reconnecting")}</p>
        </div>
      )}

      {/* Error banner with retry */}
      {error && (
        <div role="alert" aria-live="assertive" className="flex items-center justify-center gap-3 border-t border-destructive/20 bg-destructive/5 px-6 py-2">
          <p className="text-sm text-destructive">{error}</p>
          {errorType === "github_auth" ? (
            <Button
              variant="outline"
              size="sm"
              onClick={() => window.open("/auth/github/login", "_blank", "width=600,height=700")}
              className="h-7 shrink-0 gap-1.5 border-destructive/30 text-xs text-destructive hover:bg-destructive/10"
            >
              <Github className="h-3 w-3" />
              {t("chat.connectGithub")}
            </Button>
          ) : errorType === "mcp_oauth2" ? (
            <Button
              variant="outline"
              size="sm"
              onClick={() => {
                const serverId = currentMCPServer?.id || selectedMCPServerIds[0];
                if (serverId) {
                  const popup = window.open(
                    getMCPOAuth2LoginURL(serverId, window.location.href),
                    "_blank",
                    "width=600,height=700"
                  );
                  const handler = (e: MessageEvent) => {
                    if (e.data?.type === "mcp-oauth-complete") {
                      window.removeEventListener("message", handler);
                      retry();
                    }
                  };
                  window.addEventListener("message", handler);
                }
              }}
              className="h-7 shrink-0 gap-1.5 border-destructive/30 text-xs text-destructive hover:bg-destructive/10"
            >
              <KeyRound className="h-3 w-3" />
              Conectar
            </Button>
          ) : (
            <Button
              variant="outline"
              size="sm"
              onClick={() => retry(undefined)}
              className="h-7 gap-1.5 border-destructive/30 text-xs text-destructive hover:bg-destructive/10"
            >
              <RefreshCw className="h-3 w-3" />
              {t("common.retry")}
            </Button>
          )}
        </div>
      )}

      {/* Input area */}
      <ChatInput
        isMCP={isMCP}
        isInputDisabled={isInputDisabled}
        isLoading={isLoading}
        input={input}
        setInput={setInput}
        mentionOptions={mentionOptions}
        showMentionHint={isGroup}
        pendingAttachments={pendingAttachments}
        onRemoveAttachment={handleRemoveAttachment}
        onFileSelect={handleFileSelect}
        onSend={handleSend}
        onStop={stop}
        widthCls={widthCls}
        inputRef={inputRef}
        fileInputRef={fileInputRef}
      />

      {/* MCP Tools Panel Dialog */}
      {isMCP && <MCPToolsPanel isOpen={showToolsPanel} onClose={() => setShowToolsPanel(false)} />}
    </div>
  );
}
