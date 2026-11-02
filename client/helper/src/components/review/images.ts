import { TImageInput } from '@polo/common/api/notes';
import { useEffect, useRef, useState } from 'react';

// The images pasted in a note or a reply are compressed here, before they are sent: WebP (JPEG where
// the browser does not write WebP), 2560 pixels on their long side at most, about a megabyte. Polo
// takes six of 1.5 MB at most, a note or a reply (pkg/models/note-image.go)

export const imagesLimit = 6;
const maxSide = 2560;
const target = 1024 * 1024;
const limit = 1536 * 1024;
const kept = ['image/webp', 'image/jpeg', 'image/png'];

/** A pasted image: compressed (blob), or being compressed, or that could not be */
export type TPasted = { key: number; preview?: string; blob?: Blob; width?: number; height?: number; error?: string };

/**
 * pastedImages are the images of a paste; none when it holds text as well (the cells of a spreadsheet,
 * a file copied by name): that pastes as text
 */
export const pastedImages = (data: DataTransfer | null): File[] => {
    if (!data || data.types.includes('text/plain')) return [];
    const files = [...data.files].filter(f => f.type.startsWith('image/'));
    if (files.length) return files;
    return [...data.items].filter(i => i.kind === 'file' && i.type.startsWith('image/')).map(i => i.getAsFile()).filter((f): f is File => !!f);
};

const encode = (canvas: HTMLCanvasElement, type: string, quality: number) =>
    new Promise<Blob | null>(resolve => canvas.toBlob(resolve, type, quality));

/** compress makes an image light enough to send, and readable still: smaller steps until it weighs the target */
export async function compress(file: Blob): Promise<{ blob: Blob; width: number; height: number }> {
    const bitmap = await createImageBitmap(file);
    try {
        const scale = Math.min(1, maxSide / Math.max(bitmap.width, bitmap.height));
        let result: { blob: Blob; width: number; height: number } | null = null;
        for (const step of [{ quality: 0.85, size: 1 }, { quality: 0.72, size: 1 }, { quality: 0.72, size: 0.8 }, { quality: 0.65, size: 0.64 }, { quality: 0.6, size: 0.5 }]) {
            const width = Math.max(1, Math.round(bitmap.width * scale * step.size));
            const height = Math.max(1, Math.round(bitmap.height * scale * step.size));
            const canvas = document.createElement('canvas');
            canvas.width = width;
            canvas.height = height;
            const context = canvas.getContext('2d')!;
            context.imageSmoothingQuality = 'high';
            context.drawImage(bitmap, 0, 0, width, height);
            let blob = await encode(canvas, 'image/webp', step.quality);
            if (blob?.type !== 'image/webp') {
                // JPEG has no transparency: white under it
                context.globalCompositeOperation = 'destination-over';
                context.fillStyle = '#fff';
                context.fillRect(0, 0, width, height);
                blob = await encode(canvas, 'image/jpeg', step.quality);
            }
            if (!blob) break;
            result = { blob, width, height };
            if (blob.size <= target) break;
        }
        // The file as pasted, when it is lighter already (a small PNG stays sharp)
        if (kept.includes(file.type) && scale === 1 && file.size <= Math.min(result?.blob.size ?? limit, limit)) {
            result = { blob: file, width: bitmap.width, height: bitmap.height };
        }
        if (!result || result.blob.size > limit) throw new Error('too large');
        return result;
    } finally {
        bitmap.close();
    }
}

/** asInput is an image as Polo takes it: base64 */
export const asInput = (blob: Blob) => new Promise<TImageInput>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve({ data: String(reader.result).replace(/^data:[^,]*,/, '') });
    reader.onerror = () => reject(reader.error);
    reader.readAsDataURL(blob);
});

/** usePasted are the images pasted while writing: compressed as they come, removed, sent, cleared */
export function usePasted() {
    const [images, setImages] = useState<TPasted[]>([]);
    const [error, setError] = useState<string | null>(null);
    const next = useRef(0);
    const previews = useRef<string[]>([]);
    useEffect(() => () => previews.current.forEach(url => URL.revokeObjectURL(url)), []);

    const update = (key: number, change: Partial<TPasted>) => setImages(list => list.map(i => i.key === key ? { ...i, ...change } : i));
    const paste = (e: React.ClipboardEvent) => {
        const files = pastedImages(e.clipboardData);
        if (!files.length) return;
        e.preventDefault();
        setError(null);
        const room = imagesLimit - images.length;
        if (files.length > room) setError(`${imagesLimit} images at most`);
        for (const file of files.slice(0, Math.max(0, room))) {
            const key = next.current++;
            setImages(list => [...list, { key }]);
            compress(file).then(({ blob, width, height }) => {
                const preview = URL.createObjectURL(blob);
                previews.current.push(preview);
                update(key, { blob, width, height, preview });
            }, err => update(key, { error: err?.message === 'too large' ? 'Too large, even compressed' : 'Not an image the browser reads' }));
        }
    };
    const remove = (key: number) => { setImages(list => list.filter(i => i.key !== key)); setError(null); };
    const ready = images.filter(i => i.blob);
    return {
        images,
        error,
        paste,
        remove,
        clear: () => { setImages([]); setError(null); },
        /** Some are still being compressed */
        busy: images.some(i => !i.blob && !i.error),
        count: ready.length,
        inputs: () => Promise.all(ready.map(i => asInput(i.blob!))),
    };
}
