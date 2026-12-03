"use client";

import type { ReactNode } from "react";

import { ListPagination } from "./list-controls";

const samplesPerPage = 5;

export function SamplePage<T>({
  items,
  selected,
  onSelect,
  grid = false,
  children,
}: {
  items: readonly T[];
  selected: number;
  onSelect: (index: number) => void;
  grid?: boolean;
  children: (item: T, index: number) => ReactNode;
}) {
  const page = Math.floor(Math.max(0, Math.min(selected, items.length - 1)) / samplesPerPage);
  const start = page * samplesPerPage;

  return (
    <div
      className={
        grid
          ? "grid min-w-0 gap-3 @min-[40rem]/sample-preview:grid-cols-2 [&>nav]:col-span-full"
          : "flex min-w-0 flex-col gap-3"
      }
    >
      {items.slice(start, start + samplesPerPage).map((item, index) => children(item, start + index))}
      {items.length > samplesPerPage && (
        <ListPagination
          index={page}
          size={samplesPerPage}
          total={items.length}
          hasNext={start + samplesPerPage < items.length}
          onPage={(next) => onSelect(next * samplesPerPage)}
        />
      )}
    </div>
  );
}
