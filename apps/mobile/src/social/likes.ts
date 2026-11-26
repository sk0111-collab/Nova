import { create } from 'zustand';

interface LikeState {
  /** Optimistic only: the API owns like counts; it exposes no per-user flag. */
  likedIds: string[];
  markLiked(id: string, liked: boolean): void;
  isLiked(id: string): boolean;
}

export const useLikes = create<LikeState>((set, get) => ({
  likedIds: [],
  markLiked: (id, liked) =>
    set((state) => ({
      likedIds: liked
        ? Array.from(new Set([...state.likedIds, id]))
        : state.likedIds.filter((value) => value !== id),
    })),
  isLiked: (id) => get().likedIds.includes(id),
}));
