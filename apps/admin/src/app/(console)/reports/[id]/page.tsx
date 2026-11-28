import { ReportDetailScreen } from '@/features/console/screens';

export default async function ReportDetailPage({ params }: { params: Promise<{ id: string }> }) {
  const { id } = await params;
  return <ReportDetailScreen id={id} />;
}
