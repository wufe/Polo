import { INote, INoteImage, noteImageURL } from '@polo/common/api/notes';

/** The path of a page (the note's URL keeps the query and the fragment too) */
export const pathOf = (url: string) => {
    try {
        return new URL(url, location.origin).pathname;
    } catch {
        return url;
    }
};

export const onThisPage = (note: INote) => pathOf(note.page.url) === location.pathname;

export const shortCommit = (id: string) => id.slice(0, 7);

/** Who wrote it: Polo has no names without global.auth */
export const authorName = (name: string) => name || 'Someone';

export const initial = (name: string) => (name.trim()[0] ?? '·').toUpperCase();

const palette = ['#e09a9a', '#a796c4', '#8fc79c', '#d6bd92', '#8fb8d6', '#d69ec4'];

/** avatarColor gives each name its colour; agents get theirs */
export const avatarColor = (name: string, agent = false) => {
    if (agent) return '#d6bd92';
    let hash = 0;
    for (const c of name) hash = (hash * 31 + c.charCodeAt(0)) | 0;
    return palette[Math.abs(hash) % palette.length];
};

export const ago = (iso: string) => {
    const seconds = (Date.now() - new Date(iso).getTime()) / 1000;
    if (seconds < 60) return 'Just now';
    if (seconds < 3600) return `${Math.floor(seconds / 60)}m ago`;
    if (seconds < 86400) return `${Math.floor(seconds / 3600)}h ago`;
    if (seconds < 2 * 86400) return 'Yesterday';
    if (seconds < 7 * 86400) return `${Math.floor(seconds / 86400)} days ago`;
    return new Date(iso).toLocaleDateString();
};

/** Where the commit of a note is, seen from the session's */
export const commitText = (note: INote) => {
    const left = `Left on ${shortCommit(note.commitID)}`;
    if (note.behind === 0) return `${left} · this commit`;
    if (note.behind > 0) return `${left} · ${note.behind} ${note.behind === 1 ? 'commit' : 'commits'} ago`;
    return `${left} · not in the history of this commit`;
};

/** The text of a note or a reply, on one line, with links to its images (they open for who may read the notes) */
const oneLine = (note: string, text: string, images: INoteImage[] = []) => [
    text.replace(/\n+/g, ' '),
    ...images.map((image, i) => `[image${images.length > 1 ? ` ${i + 1}` : ''}](${location.origin}${noteImageURL(note, image.id)})`),
].filter(Boolean).join(' ');

/** notesMarkdown is what Copy gives: the open notes, ready for an issue or a pull request */
export const notesMarkdown = (notes: INote[], checkout: string, commitID: string) => {
    const lines = [`## Review · ${checkout} @ ${shortCommit(commitID)}`, ''];
    for (const note of notes) {
        const on = note.behind === 0 ? '' : `, on ${shortCommit(note.commitID)}`;
        lines.push(`${note.number}. **${note.element.label}** on \`${note.page.url}\` — ${oneLine(note.id, note.text, note.images)} _(${authorName(note.author)}${on})_`);
        lines.push(`   \`${note.element.selector}\``);
        for (const reply of note.replies) lines.push(`   - ${authorName(reply.author)}: ${oneLine(note.id, reply.text, reply.images)}`);
    }
    return lines.join('\n');
};
