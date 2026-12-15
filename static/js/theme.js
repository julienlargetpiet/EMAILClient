/* ==========================================
   THEME MANAGEMENT
   ========================================== */

(() => {

    const root = document.documentElement;

    const storageKey = "theme";

    const systemTheme = window.matchMedia(
        "(prefers-color-scheme: dark)"
    );


    /* ==========================================
       Retrieve the saved theme
       ========================================== */

    function getSavedTheme() {

        try {

            const theme = localStorage.getItem(storageKey);

            if (theme === "light" || theme === "dark") {

                return theme;

            }

        } catch (error) {

            console.warn("Unable to retrieve theme:", error);

        }

        return null;

    }


    /* ==========================================
       Retrieve the system preference
       ========================================== */

    function getSystemTheme() {

        return systemTheme.matches ? "dark" : "light";

    }


    /* ==========================================
       Apply the theme
       ========================================== */

    function applyTheme(theme) {

        root.dataset.theme = theme;

        updateThemeButtons(theme);

    }


    /* ==========================================
       Persist the theme
       ========================================== */

    function saveTheme(theme) {

        try {

            localStorage.setItem(storageKey, theme);

        } catch (error) {

            console.warn("Unable to save theme:", error);

        }

    }


    /* ==========================================
       Update theme button labels
       ========================================== */

    function updateThemeButtons(theme) {

        document.querySelectorAll("[data-theme-toggle]")
            .forEach(button => {

                if (theme === "dark") {

                    button.textContent = "☀ Light";

                    button.setAttribute(
                        "aria-label",
                        "Switch to light theme"
                    );

                } else {

                    button.textContent = "☾ Dark";

                    button.setAttribute(
                        "aria-label",
                        "Switch to dark theme"
                    );

                }

            });

    }


    /* ==========================================
       Toggle the current theme
       ========================================== */

    function toggleTheme() {

        const currentTheme = root.dataset.theme;

        const nextTheme =
            currentTheme === "dark" ? "light" : "dark";

        applyTheme(nextTheme);

        saveTheme(nextTheme);

    }


    /* ==========================================
       Initial theme application

       Executed immediately to prevent a flash
       of the wrong theme during page loading.
       ========================================== */

    applyTheme(
        getSavedTheme() || getSystemTheme()
    );


    /* ==========================================
       Initialize theme controls
       ========================================== */

    document.addEventListener("DOMContentLoaded", () => {

        document.querySelectorAll("[data-theme-toggle]")
            .forEach(button => {

                button.addEventListener(
                    "click",
                    toggleTheme
                );

            });

        updateThemeButtons(root.dataset.theme);

    });


    /* ==========================================
       Follow system preference changes

       Only when the user has not explicitly
       selected a theme.
       ========================================== */

    systemTheme.addEventListener("change", () => {

        if (!getSavedTheme()) {

            applyTheme(getSystemTheme());

        }

    });


    /* ==========================================
       Synchronize themes across browser tabs
       ========================================== */

    window.addEventListener("storage", event => {

        if (event.key === storageKey || event.key === null) {

            applyTheme(
                getSavedTheme() || getSystemTheme()
            );

        }

    });

})();
