import React, { useEffect } from 'react';
import { create } from 'zustand';
import { TIcon } from './icons';

export interface IToast {
    icon   : TIcon;
    color  : string;
    text   : string;
    onClick?: () => void;
}

type TToastStore = {
    toast: (IToast & { id: number }) | null;
    show : (toast: IToast) => void;
    hide : () => void;
};

let next = 0;
// One toast at a time: a new one replaces the one shown
export const useToasts = create<TToastStore>(set => ({
    toast: null,
    show: toast => set({ toast: { ...toast, id: ++next } }),
    hide: () => set({ toast: null }),
}));

export const showToast = (toast: IToast) => useToasts.getState().show(toast);

export const Toast = () => {
    const { toast, hide } = useToasts();
    useEffect(() => {
        if (!toast) return;
        const timeout = setTimeout(hide, toast.onClick ? 6000 : 3200);
        return () => clearTimeout(timeout);
    }, [toast?.id]);
    if (!toast) return null;
    const Icon = toast.icon;
    const content = <><Icon className="icon" style={{ color: toast.color }} /><span>{toast.text}</span></>;
    return toast.onClick
        ? <button key={toast.id} className="ph-toast" role="status" onClick={() => { hide(); toast.onClick!(); }}>{content}</button>
        : <div key={toast.id} className="ph-toast" role="status">{content}</div>;
};
