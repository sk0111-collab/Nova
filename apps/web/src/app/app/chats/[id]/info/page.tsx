import { ConversationInfo } from '@/features/chat/conversation-info';

export default async function ConversationInfoPage({
  params,
}: {
  params: Promise<{ id: string }>;
}) {
  const { id } = await params;
  return <ConversationInfo conversationId={id} />;
}
