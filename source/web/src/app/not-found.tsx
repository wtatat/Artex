"use client";

import Link from "next/link";

import { Button } from "@/components/ui/button";

export default function NotFound() {
  return (
    <div className="flex h-dvh flex-col items-center justify-center space-y-2 text-center">
      <h1 className="font-semibold text-2xl">Страница не найдена.</h1>
      <p className="text-muted-foreground">Запрошенная страница не найдена.</p>
      <Link prefetch={false} replace href="/function/tasks">
        <Button variant="outline">На главную</Button>
      </Link>
    </div>
  );
}
