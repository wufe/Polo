import { APIRequestResult } from "@polo/common/api/common";
import { retrieveFailedSessionAPI } from "@polo/common/api/applications";
import { useCallback } from "react";
import { useNavigate } from "react-router-dom";

/**
 * useSessionLost returns what to do when a session cannot be reached anymore:
 * show its failure if it failed, go back to the dashboard otherwise
 */
export const useSessionLost = (uuid: string, onSessionFail?: () => void) => {
    const navigate = useNavigate();
    return useCallback(async () => {
        try {
            const failed = await retrieveFailedSessionAPI(uuid);
            if (failed.result === APIRequestResult.SUCCEEDED) {
                onSessionFail?.();
                return;
            }
        } catch (e) {
            console.error(e);
        }
        navigate(`/_polo_/`);
    }, [uuid, onSessionFail]);
}
