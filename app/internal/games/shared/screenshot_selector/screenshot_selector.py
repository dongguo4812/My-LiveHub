# -*- coding: utf-8 -*-
"""My-LiveHub shared frozen-screen screenshot selector (Windows)."""
from __future__ import annotations

import ctypes
import os
import threading
import time
from datetime import datetime

from PIL import Image, ImageTk


class ScreenshotSelector:
    def __init__(self, stop_event, logger, screenshot_dir_func, on_saved=None):
        self.stop_event = stop_event
        self.log = logger
        self.screenshot_dir = screenshot_dir_func
        self.on_saved = on_saved
        self.active = False
        self.root = None
        self.image = None
        self.tkimg = None
        self.canvas = None
        self.start = None
        self.rect = None
        self.size_text = None

        self._lock = threading.RLock()
        self.cancel_requested = threading.Event()

        # 当前截图线程
        self.thread = None

        # 截图任务代次，防止旧任务影响新任务
        self._generation = 0

    def toggle(self):
        """F1：未截图则开始；截图中则取消。"""

        with self._lock:
            # F1 回调可能与注销热键同时发生；停止标记在同一把锁的保护下
            # 阻止任何新的截图线程进入，已进入的任务由 cancel() 收尾。
            if self.stop_event.is_set():
                return
            # 只有确认旧线程已经退出，才允许释放线程引用并启动新任务。
            if self.thread is not None and not self.thread.is_alive():
                if self.active:
                    self.log.debug(
                        '[截图调试] 检测到截图状态残留，自动重置'
                    )
                self.active = False
                self.root = None
                self.tkimg = None
                self.canvas = None
                self.rect = None
                self.size_text = None
                self.start = None
                self.image = None
                self.thread = None
                self.cancel_requested.clear()

            if self.thread is not None and self.thread.is_alive():
                if self.active:
                    self.cancel_requested.set()
                    self.log.debug("F1 已触发：取消截图任务")
                else:
                    self.log.debug("截图任务正在完成收尾，暂不启动新任务")
                return

            # 启动新截图任务
            self.active = True
            self.cancel_requested.clear()
            self._generation += 1
            generation = self._generation

            thread = threading.Thread(
                target=self.begin,
                args=(generation,),
                daemon=True,
                name='ScreenshotSelector'
            )

            self.thread = thread

            try:
                thread.start()
                self.log.debug("F1 已触发：启动截图任务，任务编号=%s", generation)
            except Exception:
                self.active = False
                self.thread = None
                self.cancel_requested.clear()
                self.log.exception('截图线程启动失败')

    def capture(self):
        """捕获整个虚拟桌面。"""
        import mss

        with mss.mss() as sct:
            mon = sct.monitors[0]
            raw = sct.grab(mon)
            img = Image.frombytes(
                'RGB',
                raw.size,
                raw.rgb
            )
            return img, mon

    def begin(self, generation):
        """在独立线程创建截图窗口。"""

        root = None

        try:
            if os.name != 'nt':
                self.log.warning('全局截图热键只支持 Windows')
                return

            self.log.debug(
                '[截图调试] 截图线程开始运行，任务编号=%s',
                generation
            )

            # 捕获当前屏幕画面
            try:
                ctypes.windll.dwmapi.DwmFlush()
            except Exception:
                pass

            time.sleep(0.03)

            self.log.debug('[截图调试] 开始捕获屏幕')

            img, mon = self.capture()

            self.log.debug(
                '[截图调试] 屏幕捕获完成：%dx%d',
                img.width,
                img.height
            )

            # 捕获过程中如果收到取消请求，则不再创建窗口。
            if self.cancel_requested.is_set():
                self.log.debug('[截图调试] 屏幕捕获后收到取消请求')
                return

            with self._lock:
                if generation != self._generation or not self.active:
                    self.log.debug('[截图调试] 截图任务已失效，不再创建窗口')
                    return

                self.image = img

            import tkinter as tk

            root = tk.Tk()

            root.overrideredirect(True)
            root.attributes('-topmost', True)
            root.configure(bg='black')

            root.geometry(
                f"{img.width}x{img.height}"
                f"+{mon['left']}+{mon['top']}"
            )

            tkimg = ImageTk.PhotoImage(img)

            canvas = tk.Canvas(
                root,
                width=img.width,
                height=img.height,
                highlightthickness=0,
                cursor='crosshair'
            )

            canvas.pack(fill='both', expand=True)

            canvas.create_image(
                0,
                0,
                anchor='nw',
                image=tkimg
            )

            with self._lock:
                if generation != self._generation or not self.active:
                    try:
                        root.destroy()
                    except Exception:
                        pass
                    return

                self.root = root
                self.tkimg = tkimg
                self.canvas = canvas

            canvas.bind(
                '<ButtonPress-1>',
                self.on_down
            )

            canvas.bind(
                '<B1-Motion>',
                self.on_move
            )

            canvas.bind(
                '<ButtonRelease-1>',
                lambda e: self.on_up(e, generation)
            )

            self.log.debug(
                '[截图调试] 截图框已创建，等待用户选择区域'
            )

            # 不绑定 ESC。
            # 再次按 F1 请求取消。
            root.after(
                100,
                lambda: self.poll_cancel(generation)
            )

            root.mainloop()

        except Exception as e:
            self.log.exception("截图任务异常退出：%s", e)

        finally:
            # 无论正常结束还是异常退出，都必须复位状态。
            self.finish(generation)

            self.log.debug(
                '[截图调试] 截图任务结束，任务编号=%s',
                generation
            )

    def poll_cancel(self, generation):
        """由 Tk 主循环定期检查取消请求。"""

        with self._lock:
            if generation != self._generation:
                return

            if not self.active:
                return

            root = self.root

        if root is None:
            return

        if self.cancel_requested.is_set():
            self.log.debug('[截图调试] 检测到取消请求，关闭截图框')
            self.finish(generation)
            return

        try:
            root.after(
                100,
                lambda: self.poll_cancel(generation)
            )
        except Exception:
            self.log.debug('[截图调试] 截图窗口已关闭')

    def on_down(self, e):
        if self.canvas is None:
            return

        self.start = (e.x, e.y)

        if self.rect is not None:
            self.canvas.delete(self.rect)

        if self.size_text is not None:
            self.canvas.delete(self.size_text)

        self.rect = self.canvas.create_rectangle(
            e.x,
            e.y,
            e.x,
            e.y,
            outline='#FF3030',
            width=3
        )

        self.size_text = self.canvas.create_text(
            e.x + 6,
            e.y + 6,
            anchor='nw',
            fill='white',
            font=('Microsoft YaHei', 12),
            text='0 × 0'
        )

    def on_move(self, e):
        if self.start is None or self.canvas is None:
            return

        x1, y1 = self.start
        x2, y2 = e.x, e.y

        self.canvas.coords(
            self.rect,
            x1,
            y1,
            x2,
            y2
        )

        self.canvas.coords(
            self.size_text,
            min(x1, x2) + 6,
            min(y1, y2) + 6
        )

        self.canvas.itemconfigure(
            self.size_text,
            text=f'{abs(x2 - x1)} × {abs(y2 - y1)}'
        )

    def on_up(self, e, generation=None):
        if self.start is None or self.image is None:
            return

        if generation is None:
            generation = self._generation

        x1, y1 = self.start
        x2, y2 = e.x, e.y

        box = (
            min(x1, x2),
            min(y1, y2),
            max(x1, x2),
            max(y1, y2)
        )

        # 保存截图所需图像引用
        img = self.image

        # 先关闭截图框
        self.finish(generation)

        if (
            box[2] - box[0] < 5
            or box[3] - box[1] < 5
        ):

            return

        try:
            crop = img.crop(box)

            folder = self.screenshot_dir()
            # 目录可能在程序运行期间被手动删除；只在实际保存截图时按需重建。
            folder.mkdir(parents=True, exist_ok=True)

            stamp = (
                datetime.now().strftime('%Y%m%d_%H%M%S_')
                + f'{int(datetime.now().microsecond / 1000):03d}'
            )

            path = folder / f'GameShot_{stamp}.png'

            crop.save(path, 'PNG')
            if self.on_saved is not None:
                self.on_saved(path)


        except Exception as ex:
            self.log.exception('保存截图失败：%s', ex)

    def finish(self, generation=None):
        """关闭当前选择窗口并恢复 F1 的下一次启动能力。"""

        with self._lock:
            # 防止旧截图任务关闭新截图任务的窗口。
            if generation is not None and generation != self._generation:
                return

            root = self.root

            self.root = None
            self.tkimg = None
            self.canvas = None
            self.rect = None
            self.size_text = None
            self.start = None
            self.image = None

            self.active = False
            # 保留线程引用，直到下一次 F1 确认该线程已真正退出。
            self.cancel_requested.clear()

        if root is not None:
            try:
                root.quit()
            except Exception:
                pass

            try:
                root.destroy()
            except Exception:
                pass

    def cancel(self):
        """保留接口，但不绑定全局 ESC。"""

        with self._lock:
            if not self.active:
                return

            self.cancel_requested.set()



