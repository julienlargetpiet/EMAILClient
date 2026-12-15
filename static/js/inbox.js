/* ==========================================
   INBOX — MESSAGE SELECTION
   ========================================== */

(() => {

    const bulkForm = document.getElementById("bulk-form");

    const selectAll = document.getElementById("select-all");

    const selectionCount = document.getElementById(
        "selection-count"
    );

    if (!bulkForm || !selectAll || !selectionCount) {

        return;

    }


    /* ==========================================
       Retrieve message selection controls
       ========================================== */

    const checkboxes = Array.from(

        document.querySelectorAll(
            'input[type="checkbox"][name="uids"][form="bulk-form"]'
        )

    );

    const actionControls = bulkForm.querySelectorAll(
        'button[type="submit"], select, input[type="checkbox"]'
    );


    /* ==========================================
       Update message row highlighting
       ========================================== */

    function updateRow(checkbox) {

        const row = checkbox.closest("tr");

        if (row) {

            row.classList.toggle(
                "is-selected",
                checkbox.checked
            );

        }

    }


    /* ==========================================
       Update selection state
       ========================================== */

    function updateSelection() {

        const selectedCount = checkboxes.filter(
            checkbox => checkbox.checked
        ).length;

        const totalCount = checkboxes.length;


        // Update the selection counter.

        selectionCount.textContent =
            `${selectedCount} selected`;


        // Update the select-all checkbox.

        selectAll.checked =
            totalCount > 0 &&
            selectedCount === totalCount;

        selectAll.indeterminate =
            selectedCount > 0 &&
            selectedCount < totalCount;

        selectAll.disabled = totalCount === 0;


        // Disable bulk actions when nothing is selected.

        actionControls.forEach(button => {

            button.disabled = selectedCount === 0;

        });

    }


    /* ==========================================
       Individual message selection
       ========================================== */

    checkboxes.forEach(checkbox => {

        checkbox.addEventListener("change", () => {

            updateRow(checkbox);

            updateSelection();

        });

    });


    /* ==========================================
       Select or deselect all messages
       ========================================== */

    selectAll.addEventListener("change", () => {

        const checked = selectAll.checked;

        checkboxes.forEach(checkbox => {

            checkbox.checked = checked;

            updateRow(checkbox);

        });

        updateSelection();

    });


    /* ==========================================
       Initialize selection state
       ========================================== */

    checkboxes.forEach(updateRow);

    updateSelection();


    /* ==========================================
       Restore state after browser navigation
       ========================================== */

    window.addEventListener("pageshow", () => {

        checkboxes.forEach(updateRow);

        updateSelection();

    });

})();
