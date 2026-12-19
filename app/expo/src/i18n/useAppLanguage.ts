import { useTranslation } from "react-i18next";
import { create } from "zustand";
import { getDemoInitialLanguage } from "@/engine/demoRuntimeLoader";
import i18n from "./index";
import { type LanguagePreference, resolvePreference } from "./languages";

type LanguageStoreState = {
  language: LanguagePreference;
  setLanguagePreference: (language: LanguagePreference) => void;
};

const useLanguageStore = create<LanguageStoreState>((set) => ({
  language: getDemoInitialLanguage() ?? "system",
  setLanguagePreference: (language) => set({ language }),
}));

export function applyLanguagePreference(
  pref: LanguagePreference | string | null | undefined,
): void {
  void i18n.changeLanguage(resolvePreference(pref));
}

export function useAppLanguage() {
  const { i18n: instance } = useTranslation();
  const preference = useLanguageStore((s) => s.language);
  const setLanguage = async (language: LanguagePreference) => {
    useLanguageStore.getState().setLanguagePreference(language);
    await instance.changeLanguage(resolvePreference(language));
  };
  return { preference, resolvedLanguage: instance.language, setLanguage };
}
