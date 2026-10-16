import { useUIStore } from "@polo/common/state/ui-store";

export const useModal = () => {
    const show = useUIStore(state => state.showModal);
    const hide = useUIStore(state => state.hideModal);
    return { show, hide };
}
