"use client";

import { useEffect, useRef, useState } from "react";

import { useRouter } from "next/navigation";

import { AlertTriangle, ShieldCheck } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogClose, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { api } from "@/lib/api";
import { auth } from "@/lib/auth";

export default function LoginPage() {
  const router = useRouter();
  const [password, setPassword] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(false);
  const [checking, setChecking] = useState(true);
  const [agreed, setAgreed] = useState(false);
  const [termsOpen, setTermsOpen] = useState(false);
  const [readToEnd, setReadToEnd] = useState(false);
  const termsBodyRef = useRef<HTMLDivElement>(null);

  // 滚动到条款底部（含无需滚动即可完整展示的情况）方可点击「同意」。
  function handleTermsScroll() {
    const el = termsBodyRef.current;
    if (!el) return;
    if (el.scrollTop + el.clientHeight >= el.scrollHeight - 8) setReadToEnd(true);
  }

  useEffect(() => {
    if (!termsOpen) return;
    // 打开时重置，并处理内容本就不足一屏、无法触发滚动的场景。
    setReadToEnd(false);
    const el = termsBodyRef.current;
    if (el && el.scrollHeight <= el.clientHeight + 8) setReadToEnd(true);
  }, [termsOpen]);

  useEffect(() => {
    // 已登录直接进主界面（静态导出下无 middleware 代劳这层跳转）。
    const token = auth.getToken();
    if (token) {
      // localStorage 可能仍有凭据但 cookie 已丢失。先同步，再发起全新请求，
      // 避免服务端守卫或路由缓存把跳转送回仍处于 checking 状态的登录页。
      auth.setToken(token);
      window.location.replace("/function/tasks");
      return;
    }
    api
      .authStatus()
      .then(({ initialized }) => {
        if (!initialized) router.replace("/setup");
      })
      .catch(() => setError("Не удалось подключиться к серверу"))
      .finally(() => setChecking(false));
  }, [router]);

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!agreed) {
      setError("Сначала прочитайте и примите условия использования");
      return;
    }
    setLoading(true);
    setError("");
    try {
      const { token } = await api.login("ARTEX", password);
      auth.setToken(token);
      window.location.replace("/function/tasks");
    } catch {
      setError("Неверное имя пользователя или пароль");
    } finally {
      setLoading(false);
    }
  }

  if (checking) {
    return (
      <div role="status" className="flex min-h-dvh items-center justify-center text-muted-foreground">
        Проверка входа…
      </div>
    );
  }

  return (
    <div className="flex h-dvh">
      {/* Left panel */}
      <div className="hidden flex-col items-center justify-center bg-primary p-12 text-center lg:flex lg:w-1/3">
        <div className="relative flex items-center justify-center">
          <div className="absolute size-80 rounded-full border border-primary-foreground/10" />
          <div className="absolute size-60 rounded-full border border-primary-foreground/15" />
          <div className="absolute size-40 rounded-full border border-primary-foreground/20" />
          {/* eslint-disable-next-line @next/next/no-img-element */}
          <img src="/logo.png" alt="ARTEX" width={160} height={160} className="relative brightness-0 invert" />
        </div>
      </div>

      {/* Right panel */}
      <div className="flex w-full items-center justify-center bg-background p-8 lg:w-2/3">
        <div className="w-full max-w-md space-y-10 py-24 lg:py-32">
          <div className="space-y-4 text-center">
            <h2 className="text-2xl font-medium tracking-tight">Войти</h2>
            <p className="mx-auto max-w-xl text-muted-foreground">Введите пароль, чтобы продолжить работу в ARTEX</p>
          </div>
          <form onSubmit={handleSubmit} className="flex flex-col gap-4">
            <div className="space-y-1.5">
              <Label htmlFor="username">Имя пользователя</Label>
              <Input id="username" value="ARTEX" readOnly className="bg-muted text-muted-foreground" />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="password">Пароль</Label>
              <Input
                id="password"
                type="password"
                value={password}
                onChange={(e) => setPassword(e.target.value)}
                placeholder="Введите пароль"
                autoFocus
                autoComplete="current-password"
              />
            </div>
            <div className="flex items-start gap-2">
              <Checkbox
                id="agree-terms"
                checked={agreed}
                onCheckedChange={(v) => setAgreed(v === true)}
                className="mt-0.5"
              />
              <Label htmlFor="agree-terms" className="text-sm font-normal leading-relaxed text-muted-foreground">
                Я прочитал и принимаю
                <button
                  type="button"
                  onClick={() => setTermsOpen(true)}
                  className="mx-0.5 font-medium text-primary underline-offset-4 hover:underline"
                >
                  «Условия использования»
                </button>
              </Label>
            </div>
            {error && <p className="text-sm text-destructive">{error}</p>}
            <Button type="submit" className="w-full" disabled={loading || !password || !agreed}>
              {loading ? "Вход…" : "Войти"}
            </Button>
          </form>
        </div>
      </div>

      <Dialog open={termsOpen} onOpenChange={setTermsOpen}>
        <DialogContent className="gap-0 p-0 sm:max-w-2xl">
          <DialogHeader className="flex-row items-center gap-3 border-b px-6 py-4">
            <div className="flex size-10 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-primary">
              <ShieldCheck className="size-5" />
            </div>
            <div className="space-y-0.5">
              <DialogTitle className="text-base">Условия использования ARTEX и ограничение ответственности</DialogTitle>
              <p className="text-xs text-muted-foreground">
                Версия 1.0 · Действует с 18.09.2026 · Перед входом прочитайте все условия
              </p>
            </div>
          </DialogHeader>

          <div
            ref={termsBodyRef}
            onScroll={handleTermsScroll}
            className="max-h-[60vh] space-y-5 overflow-y-auto px-6 py-5 text-sm leading-relaxed text-muted-foreground"
          >
            <p className="rounded-lg border bg-muted/40 p-3 text-foreground/80">
              Эти условия использования и ограничение ответственности (далее — «Условия») определяют соглашение между вами, автором проекта ARTEX и его участниками относительно использования программы. Перед использованием внимательно прочитайте и осмыслите все положения, особенно выделенные ограничения ответственности и запреты.
              <span className="font-medium text-foreground">
                {" "}
                Скачивание, установка, посещение или любое использование программы означает, что вы прочитали, поняли и принимаете все Условия.
              </span>
            </p>

            <section className="space-y-1.5">
              <h4 className="flex items-center gap-2 font-medium text-foreground">
                <span className="flex size-5 items-center justify-center rounded-md bg-muted text-xs font-semibold text-muted-foreground">
                  1
                </span>
                1. Определения и открытая лицензия
              </h4>
              <p className="pl-7">
                ARTEX — программа с открытым исходным кодом, распространяемая по GNU Affero General Public License v3.0 (AGPL-3.0). В соответствии с лицензией вы можете использовать, копировать, изменять и распространять программу. Производные работы, включая доступные третьим лицам сетевые сервисы, также должны распространяться по AGPL-3.0 с предоставлением пользователям полного соответствующего исходного кода. Полный текст лицензии приведён в прилагаемом файле LICENSE.
              </p>
            </section>

            <section className="space-y-1.5">
              <h4 className="flex items-center gap-2 font-medium text-foreground">
                <span className="flex size-5 items-center justify-center rounded-md bg-muted text-xs font-semibold text-muted-foreground">
                  2
                </span>
                2. Область разрешённого использования
              </h4>
              <p className="pl-7">
                Программа предназначена только для самостоятельного обучения, изучения кода, исследования принципов безопасности и технических проверок в созданной вами локальной изолированной среде. Допустимы обучение, научные исследования, обзор кода и другие неатакующие и неразрушительные цели. Использование для иных целей, прямо не разрешённых этим пунктом, запрещено.
              </p>
            </section>

            <section className="space-y-2">
              <h4 className="flex items-center gap-2 font-medium text-destructive">
                <span className="flex size-5 items-center justify-center rounded-md bg-destructive/10 text-xs font-semibold text-destructive">
                  3
                </span>
                <AlertTriangle className="size-4" />
                3. Запрещённые действия
              </h4>
              <ul className="ml-7 list-decimal space-y-1.5 rounded-lg border border-destructive/20 bg-destructive/5 p-3 pl-8 text-foreground/80 marker:text-destructive/70">
                <li>
                  Запрещены сканирование, зондирование, эксплуатация и атаки на любые сайты, онлайн-сервисы и сетевые системы других лиц или третьих сторон, независимо от наличия разрешения или принадлежности активов вам;
                </li>
                <li>Запрещено использовать программу для реального тестирования на проникновение, противоборства, учений красных и синих команд и в производственной среде;</li>
                <li>Запрещено использовать программу для незаконного проникновения, кражи данных, вымогательства, DoS/DDoS и любых разрушительных или преступных действий;</li>
                <li>Запрещено удалять, изменять или обходить сведения об авторских правах, лицензии и предупреждения безопасности в программе и её результатах;</li>
                <li>Запрещены действия, нарушающие законы, правила и нормативные требования вашей страны или региона.</li>
              </ul>
            </section>

            <section className="space-y-1.5">
              <h4 className="flex items-center gap-2 font-medium text-foreground">
                <span className="flex size-5 items-center justify-center rounded-md bg-muted text-xs font-semibold text-muted-foreground">
                  4
                </span>
                4. Интеллектуальная собственность
              </h4>
              <p className="pl-7">
                Авторские права и связанная интеллектуальная собственность принадлежат автору проекта и его участникам. Ваши права предоставляются в пределах AGPL-3.0. Помимо прямо предоставленных лицензией прав, эти Условия не предоставляют иных прав явно или подразумеваемым образом.
              </p>
            </section>

            <section className="space-y-1.5">
              <h4 className="flex items-center gap-2 font-medium text-foreground">
                <span className="flex size-5 items-center justify-center rounded-md bg-muted text-xs font-semibold text-muted-foreground">
                  5
                </span>
                5. Данные и конфиденциальность
              </h4>
              <p className="pl-7">
                Программа имеет открытый исходный код и может развёртываться самостоятельно. Автор не управляет централизованным сервисом и не собирает и не загружает данные вашего использования. Все данные, которые вы создаёте, обрабатываете или получаете при использовании, находятся под вашим контролем. Вы отвечаете за их законность и безопасность, а также за последствия ненадлежащей обработки.
              </p>
            </section>

            <section className="space-y-1.5">
              <h4 className="flex items-center gap-2 font-medium text-foreground">
                <span className="flex size-5 items-center justify-center rounded-md bg-muted text-xs font-semibold text-muted-foreground">
                  6
                </span>
                6. Соблюдение требований и юридическая ответственность
              </h4>
              <p className="pl-7">
                Вы самостоятельно обязаны соблюдать все законы вашей страны или региона о кибербезопасности, безопасности данных, защите персональной информации и компьютерных преступлениях. Для материкового Китая это включает, в частности, законы о кибербезопасности, безопасности данных и защите персональной информации, а также применимые судебные разъяснения.
                <span className="font-medium text-foreground">
                  {" "}
                  Всю юридическую ответственность и последствия нарушения этих законов или Условий вы несёте самостоятельно; автор программы и участники проекта за них не отвечают.
                </span>
              </p>
            </section>

            <section className="space-y-1.5">
              <h4 className="flex items-center gap-2 font-medium text-foreground">
                <span className="flex size-5 items-center justify-center rounded-md bg-muted text-xs font-semibold text-muted-foreground">
                  7
                </span>
                7. Отсутствие гарантий и ограничение ответственности
              </h4>
              <p className="pl-7">
                Программа предоставляется «как есть» (AS IS) и «по мере доступности» (AS AVAILABLE), без каких-либо явных или подразумеваемых гарантий, включая товарную пригодность, пригодность для конкретной цели, точность и ненарушение прав. В максимальной степени, разрешённой применимым законодательством, автор и участники проекта не отвечают за прямые, косвенные, случайные, особые или последующие убытки от использования или невозможности использования программы независимо от корректности её применения, включая потерю данных, повреждение систем, перерывы в работе, упущенную прибыль и правовые споры.
              </p>
            </section>

            <section className="space-y-1.5">
              <h4 className="flex items-center gap-2 font-medium text-foreground">
                <span className="flex size-5 items-center justify-center rounded-md bg-muted text-xs font-semibold text-muted-foreground">
                  8
                </span>
                8. Изменение и толкование условий
              </h4>
              <p className="pl-7">
                Автор может обновлять Условия в связи с изменениями законодательства или развитием проекта. Обновления публикуются вместе с проектом и действуют с момента публикации. Продолжение использования означает принятие изменённых условий. В пределах, разрешённых законом, окончательное толкование Условий принадлежит автору проекта. Недействительность отдельного положения не влияет на остальные положения.
              </p>
            </section>
          </div>

          <DialogFooter className="mx-0 mb-0 flex-col items-stretch gap-2 rounded-b-xl px-6 sm:flex-row sm:items-center sm:justify-between">
            <p className="text-xs text-muted-foreground">
              {readToEnd ? "Прокрутите условия до конца перед подтверждением" : "Прокрутите условия до конца перед подтверждением"}
            </p>
            <DialogClose asChild>
              <Button
                type="button"
                disabled={!readToEnd}
                onClick={() => {
                  setAgreed(true);
                  setError("");
                }}
              >
                Я прочитал и принимаю все условия
              </Button>
            </DialogClose>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
