import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useState,
  useSyncExternalStore,
} from "react";
import type { ReactNode } from "react";
import { ChatManager } from "./chatManager";
import { ChannelManager } from "./channelSession";
import type { ImagePart, RepoContext, AudioPart } from "./types";

interface ChatContextValue {
  chatManager: ChatManager;
  channelManager: ChannelManager;
}

const ChatCtx = createContext<ChatContextValue | null>(null);

export function ChatProvider({ children }: { children: ReactNode }) {
  const [value] = useState(() => ({
    chatManager: new ChatManager(),
    channelManager: new ChannelManager(),
  }));

  useEffect(() => {
    return () => {
      value.chatManager.destroy();
      value.channelManager.destroy();
    };
  }, [value]);

  return <ChatCtx.Provider value={value}>{children}</ChatCtx.Provider>;
}

function useChatContext(): ChatContextValue {
  const ctx = useContext(ChatCtx);
  if (!ctx)
    throw new Error("useChat/useChannel must be used within ChatProvider");
  return ctx;
}

// eslint-disable-next-line react-refresh/only-export-components -- hook colocated with provider
export function useChat(agentId: string) {
  const { chatManager: manager } = useChatContext();

  const subscribe = useCallback(
    (listener: () => void) => manager.subscribe(agentId, listener),
    [manager, agentId],
  );

  const getSnapshot = useCallback(
    () => manager.getSnapshot(agentId),
    [manager, agentId],
  );

  const snapshot = useSyncExternalStore(subscribe, getSnapshot, getSnapshot);

  const sendMessage = useCallback(
    (
      content: string,
      images?: ImagePart[],
      repoContext?: RepoContext | null,
      audio?: AudioPart[],
    ) => manager.sendMessage(agentId, content, images, repoContext, audio),
    [manager, agentId],
  );

  const clearHistory = useCallback(
    () => manager.clearHistory(agentId),
    [manager, agentId],
  );

  const requestGreeting = useCallback(
    () => manager.requestGreeting(agentId),
    [manager, agentId],
  );

  const setOnAssistantFinal = useCallback(
    (cb: ((payload: { messageId: string; text: string }) => void) | null) =>
      manager.setOnAssistantFinal(agentId, cb),
    [manager, agentId],
  );

  return {
    messages: snapshot.messages,
    status: snapshot.status,
    error: snapshot.error,
    awaitingResponse: snapshot.awaitingResponse,
    sendMessage,
    clearHistory,
    requestGreeting,
    setOnAssistantFinal,
  };
}

// eslint-disable-next-line react-refresh/only-export-components -- hook colocated with provider
export function useChannel(channelName: string) {
  const { channelManager: manager } = useChatContext();

  const subscribe = useCallback(
    (listener: () => void) => manager.subscribe(channelName, listener),
    [manager, channelName],
  );

  const getSnapshot = useCallback(
    () => manager.getSnapshot(channelName),
    [manager, channelName],
  );

  const snapshot = useSyncExternalStore(subscribe, getSnapshot, getSnapshot);

  const clearHistory = useCallback(
    () => manager.clearChannelMessages(channelName),
    [manager, channelName],
  );

  return {
    messages: snapshot.messages,
    status: snapshot.status,
    error: snapshot.error,
    clearHistory,
  };
}
