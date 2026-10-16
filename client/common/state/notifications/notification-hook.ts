import { useUIStore } from "../ui-store";

export const useNotification = () => {
    const notify = useUIStore(state => state.addNotification);
    const dismiss = useUIStore(state => state.removeNotification);
    return { notify, dismiss };
}
