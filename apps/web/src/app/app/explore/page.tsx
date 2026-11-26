import { ExploreScreen } from '@/features/social/explore-screen';

type SearchValue = string | string[] | undefined;

function first(value: SearchValue): string {
  return typeof value === 'string' ? value : Array.isArray(value) ? (value[0] ?? '') : '';
}

export default async function ExplorePage({
  searchParams,
}: {
  searchParams: Promise<{ tab?: SearchValue; q?: SearchValue }>;
}) {
  const params = await searchParams;
  return <ExploreScreen initialTab={first(params.tab)} initialQuery={first(params.q)} />;
}
