// The Clipboard API needs a secure context (https or localhost): Polo is often served over
// plain http on a network, where only the old textarea trick works
const copyWithTextarea = (str: string) => {
    const el = document.createElement('textarea');
    el.value = str;
    el.setAttribute('readonly', '');
    el.style.position = 'absolute';
    el.style.left = '-9999px';
    document.body.appendChild(el);
    el.select();
    document.execCommand('copy');
    document.body.removeChild(el);
};

export const useClipboard = () => {
    return (str: string) => {
        if (window.isSecureContext && navigator.clipboard) {
            navigator.clipboard.writeText(str).catch(() => copyWithTextarea(str));
        } else {
            copyWithTextarea(str);
        }
    };
}
